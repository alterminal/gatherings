package auth

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gatherings/internal/database"
	"gatherings/internal/model"
	"gatherings/internal/session"
	"gatherings/internal/web"
)

// testSchemaLockKey serializes schema resets across test binaries; it
// must match the ones in internal/gatherings and internal/model. See
// that package's testDB for the rationale.
const testSchemaLockKey = int64(918273645)

// testDB connects to the local test database and resets the schema,
// mirroring internal/model's test setup (including its
// TEST_DATABASE_DRIVER=sqlite mode).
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
		if err := db.AutoMigrate(&model.Account{}, &model.OIDCIdentity{}); err != nil {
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

	if err := db.Migrator().DropTable(&model.OIDCIdentity{}, &model.Account{}); err != nil {
		t.Fatalf("drop tables: %v", err)
	}
	if err := db.AutoMigrate(&model.Account{}, &model.OIDCIdentity{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return db
}

// newTestHandler builds a Handler around the test database with stubs for
// the pieces provisioning does not touch.
func newTestHandler(t *testing.T, db *gorm.DB) *Handler {
	t.Helper()
	render, err := web.NewRenderer()
	if err != nil {
		t.Fatalf("renderer: %v", err)
	}
	return NewHandler(nil, db, session.New("test-secret"), render)
}

func TestProvisionCreatesAccountAndIdentity(t *testing.T) {
	h := newTestHandler(t, testDB(t))
	ctx := context.Background()
	issuer := "https://alterminal.com"

	id, err := h.provision(ctx, issuer, "sub-1", Claims{
		Email:         "dan@example.com",
		EmailVerified: true,
		Name:          "Dan",
	})
	if err != nil {
		t.Fatalf("provision: %v", err)
	}

	var acc model.Account
	if err := h.db.Preload("Identities").First(&acc, "id = ?", id).Error; err != nil {
		t.Fatalf("load account: %v", err)
	}
	if acc.Email != "dan@example.com" || acc.Name == nil || *acc.Name != "Dan" {
		t.Errorf("account = %+v, want email dan@example.com and name Dan", acc)
	}
	if len(acc.Identities) != 1 {
		t.Fatalf("identities = %+v, want exactly 1", acc.Identities)
	}
	got := acc.Identities[0]
	if got.Issuer != issuer || got.Subject != "sub-1" {
		t.Errorf("identity issuer/subject = %s/%s, want %s/sub-1", got.Issuer, got.Subject, issuer)
	}
	if got.LastLoginAt == nil || got.LastLoginAt.After(time.Now()) {
		t.Errorf("LastLoginAt = %v, want a timestamp not in the future", got.LastLoginAt)
	}
}

func TestProvisionSecondLoginReusesAccount(t *testing.T) {
	h := newTestHandler(t, testDB(t))
	ctx := context.Background()

	first, err := h.provision(ctx, "https://alterminal.com", "sub-1", Claims{
		Email: "dan@example.com", EmailVerified: true, Name: "Dan",
	})
	if err != nil {
		t.Fatalf("first provision: %v", err)
	}
	second, err := h.provision(ctx, "https://alterminal.com", "sub-1", Claims{
		Email: "new@example.com", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("second provision: %v", err)
	}
	if first != second {
		t.Errorf("second login account = %v, want the same as first %v", second, first)
	}

	var count int64
	if err := h.db.Model(&model.OIDCIdentity{}).Count(&count).Error; err != nil {
		t.Fatalf("count identities: %v", err)
	}
	if count != 1 {
		t.Errorf("identities = %d, want 1 (no duplicate on re-login)", count)
	}

	var ident model.OIDCIdentity
	if err := h.db.First(&ident, "issuer = ? AND subject = ?", "https://alterminal.com", "sub-1").Error; err != nil {
		t.Fatalf("load identity: %v", err)
	}
	if ident.Email == nil || *ident.Email != "new@example.com" {
		t.Errorf("identity email = %v, want refreshed new@example.com", ident.Email)
	}
}

func TestProvisionLinksExistingAccountByEmail(t *testing.T) {
	h := newTestHandler(t, testDB(t))
	ctx := context.Background()

	existing := model.Account{Email: "dan@example.com", Name: strptr("Existing Name")}
	if err := h.db.Create(&existing).Error; err != nil {
		t.Fatalf("seed account: %v", err)
	}

	id, err := h.provision(ctx, "https://alterminal.com", "sub-9", Claims{
		Email: "dan@example.com", EmailVerified: true, Name: "Should Not Overwrite",
	})
	if err != nil {
		t.Fatalf("provision: %v", err)
	}
	if id != existing.ID {
		t.Errorf("account = %v, want existing account %v", id, existing.ID)
	}

	var acc model.Account
	if err := h.db.First(&acc, "id = ?", id).Error; err != nil {
		t.Fatalf("load account: %v", err)
	}
	if acc.Name == nil || *acc.Name != "Existing Name" {
		t.Errorf("name = %v, want existing name preserved", acc.Name)
	}
}

func TestProvisionRejectsUnverifiedEmail(t *testing.T) {
	h := newTestHandler(t, testDB(t))
	ctx := context.Background()

	for name, claims := range map[string]Claims{
		"missing email":    {EmailVerified: true},
		"unverified email": {Email: "dan@example.com"},
		"neither":          {},
	} {
		_, err := h.provision(ctx, "https://alterminal.com", "sub-x", claims)
		if err == nil {
			t.Errorf("%s: expected error", name)
		}
	}

	var count int64
	if err := h.db.Model(&model.Account{}).Count(&count).Error; err != nil {
		t.Fatalf("count accounts: %v", err)
	}
	if count != 0 {
		t.Errorf("accounts = %d, want 0 (nothing provisioned without verified email)", count)
	}
}

func TestProvisionVerifiedButDifferentEmailCreatesNewAccount(t *testing.T) {
	h := newTestHandler(t, testDB(t))
	ctx := context.Background()

	a, err := h.provision(ctx, "https://alterminal.com", "sub-a", Claims{Email: "a@example.com", EmailVerified: true})
	if err != nil {
		t.Fatalf("provision a: %v", err)
	}
	b, err := h.provision(ctx, "https://alterminal.com", "sub-b", Claims{Email: "b@example.com", EmailVerified: true})
	if err != nil {
		t.Fatalf("provision b: %v", err)
	}
	if a == b {
		t.Error("two emails should map to two accounts")
	}
}

func strptr(s string) *string { return &s }
