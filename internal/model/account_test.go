package model

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gatherings/internal/database"
)

// testSchemaLockKey serializes schema resets across test binaries; it
// must match the ones in internal/gatherings and internal/auth. See
// that package's testDB for the rationale.
const testSchemaLockKey = int64(918273645)

// testDB connects to the local test database and resets the schema.
// Set TEST_DATABASE_URL to override the default local development DSN,
// or TEST_DATABASE_DRIVER=sqlite to run against a fresh SQLite file per
// test instead.
func testDB(t *testing.T) *gorm.DB {
	t.Helper()

	if os.Getenv("TEST_DATABASE_DRIVER") == database.SQLite {
		// A private database file per test: nothing is shared, so there
		// is no schema to lock or reset.
		db, err := database.Open(database.SQLite, filepath.Join(t.TempDir(), "test.db"), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			t.Fatalf("open sqlite test database: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("get underlying sql.DB: %v", err)
		}
		t.Cleanup(func() { sqlDB.Close() })
		if err := db.AutoMigrate(&Account{}, &OIDCIdentity{}, &Gathering{}, &Table{}, &GuestGroup{}, &Guest{}, &GuestGroupMember{}, &CheckinKey{}, &Gift{}, &Prize{}, &Winner{}, &File{}, &GatheringImage{}); err != nil {
			t.Fatalf("auto migrate: %v", err)
		}
		return db
	}

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@127.0.0.1:5432/gatherings_test"
	}
	db, err := database.Open(database.Postgres, dsn, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Skipf("skipping: test database unavailable: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })

	// Hold a session-level advisory lock on a dedicated connection for
	// the whole test so parallel package binaries reset the shared schema
	// one at a time. Cleanup runs LIFO, so the lock releases before
	// sqlDB.Close.
	lockConn, err := sqlDB.Conn(context.Background())
	if err != nil {
		t.Fatalf("schema lock connection: %v", err)
	}
	if _, err := lockConn.ExecContext(context.Background(), "SELECT pg_advisory_lock($1)", testSchemaLockKey); err != nil {
		t.Fatalf("acquire schema lock: %v", err)
	}
	t.Cleanup(func() {
		lockConn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", testSchemaLockKey)
		lockConn.Close()
	})

	// Drop children before parents so the reset works on every run.
	// Guest group memberships reference groups and guests, gathering
	// images reference gatherings and files, winners reference
	// gatherings, prizes and guests, so they drop first and migrate last.
	if err := db.Migrator().DropTable(&GuestGroupMember{}, &GatheringImage{}, &Winner{}, &CheckinKey{}, &Prize{}, &Gift{}, &Guest{}, &GuestGroup{}, &Table{}, &Gathering{}, &OIDCIdentity{}, &Account{}, &File{}); err != nil {
		t.Fatalf("drop tables: %v", err)
	}
	if err := db.AutoMigrate(&Account{}, &OIDCIdentity{}, &Gathering{}, &Table{}, &GuestGroup{}, &Guest{}, &GuestGroupMember{}, &CheckinKey{}, &Gift{}, &Prize{}, &Winner{}, &File{}, &GatheringImage{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return db
}

func TestCreateAccountWithIdentity(t *testing.T) {
	db := testDB(t)

	now := time.Now()
	acc := Account{
		Email: "dan@example.com",
		Name:  strptr("Dan"),
		Identities: []OIDCIdentity{{
			Issuer:      "https://accounts.google.com",
			Subject:     "1234567890",
			Email:       strptr("dan@example.com"),
			LastLoginAt: &now,
		}},
	}
	if err := db.Create(&acc).Error; err != nil {
		t.Fatalf("create account: %v", err)
	}
	if acc.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}
	if len(acc.Identities) != 1 || acc.Identities[0].ID == uuid.Nil {
		t.Fatalf("expected identity to be created with its own ID, got %+v", acc.Identities)
	}
	if acc.Identities[0].AccountID != acc.ID {
		t.Fatalf("identity AccountID = %v, want %v", acc.Identities[0].AccountID, acc.ID)
	}

	// Login lookup path: find the account by the (issuer, subject) pair.
	var got Account
	err := db.
		Preload("Identities", "issuer = ? AND subject = ?", "https://accounts.google.com", "1234567890").
		Where("id = (SELECT account_id FROM oidc_identities WHERE issuer = ? AND subject = ?)",
			"https://accounts.google.com", "1234567890").
		First(&got).Error
	if err != nil {
		t.Fatalf("find account by identity: %v", err)
	}
	if got.Email != acc.Email {
		t.Errorf("Email = %q, want %q", got.Email, acc.Email)
	}
	if len(got.Identities) != 1 || got.Identities[0].Issuer != "https://accounts.google.com" {
		t.Errorf("preloaded identities = %+v, want the linked google identity", got.Identities)
	}
}

func TestDuplicateIssuerSubjectRejected(t *testing.T) {
	db := testDB(t)

	acc := Account{
		Email:      "a@example.com",
		Identities: []OIDCIdentity{{Issuer: "https://issuer.example.com", Subject: "sub-1"}},
	}
	if err := db.Create(&acc).Error; err != nil {
		t.Fatalf("create first account: %v", err)
	}

	// A second account claiming the same (issuer, subject) must fail,
	// no matter which account it belongs to.
	dup := Account{
		Email:      "b@example.com",
		Identities: []OIDCIdentity{{Issuer: "https://issuer.example.com", Subject: "sub-1"}},
	}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatal("expected duplicate (issuer, subject) to be rejected")
	}

	// Same subject under a different issuer is a different identity and is fine.
	other := Account{
		Email:      "c@example.com",
		Identities: []OIDCIdentity{{Issuer: "https://other.example.com", Subject: "sub-1"}},
	}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create account with same subject under other issuer: %v", err)
	}
}

func TestDuplicateEmailRejected(t *testing.T) {
	db := testDB(t)

	if err := db.Create(&Account{Email: "dup@example.com"}).Error; err != nil {
		t.Fatalf("create first account: %v", err)
	}
	if err := db.Create(&Account{Email: "dup@example.com"}).Error; err == nil {
		t.Fatal("expected duplicate email to be rejected")
	}
}

func TestDeleteAccountCascadesIdentities(t *testing.T) {
	db := testDB(t)

	acc := Account{
		Email: "gone@example.com",
		Identities: []OIDCIdentity{
			{Issuer: "https://a.example.com", Subject: "sub-a"},
			{Issuer: "https://b.example.com", Subject: "sub-b"},
		},
	}
	if err := db.Create(&acc).Error; err != nil {
		t.Fatalf("create account: %v", err)
	}

	if err := db.Delete(&acc).Error; err != nil {
		t.Fatalf("delete account: %v", err)
	}

	var count int64
	if err := db.Model(&OIDCIdentity{}).Where("account_id = ?", acc.ID).Count(&count).Error; err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned identities after account delete = %d, want 0", count)
	}
}

func strptr(s string) *string { return &s }

func TestAccountLabel(t *testing.T) {
	cases := []struct {
		acc  Account
		want string
	}{
		{Account{Email: "dan@example.com", Name: strptr("王小明")}, "王小明"},
		{Account{Email: "dan@example.com"}, "dan@example.com"},
		{Account{Email: "dan@example.com", Name: strptr("")}, "dan@example.com"},
		{Account{Email: "dan@example.com", Name: nil}, "dan@example.com"},
	}
	for _, tc := range cases {
		if got := tc.acc.Label(); got != tc.want {
			t.Errorf("Label(%+v) = %q, want %q", tc.acc, got, tc.want)
		}
	}
}
