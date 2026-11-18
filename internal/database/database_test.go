package database

import (
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"gatherings/internal/model"
)

// allModels is every model the server migrates, parents first.
var allModels = []any{&model.Account{}, &model.OIDCIdentity{}, &model.Gathering{}, &model.Table{}, &model.GuestGroup{}, &model.Guest{}, &model.GuestGroupMember{}, &model.CheckinKey{}, &model.Gift{}, &model.Prize{}, &model.Winner{}, &model.File{}, &model.GatheringImage{}}

// sqliteDB opens a fresh SQLite database file with the full schema.
func sqliteDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := Open(SQLite, filepath.Join(t.TempDir(), "test.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(allModels...); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return db
}

func TestOpenUnknownDriver(t *testing.T) {
	if _, err := Open("mysql", "whatever", &gorm.Config{}); err == nil || !strings.Contains(err.Error(), "mysql") {
		t.Fatalf("Open error = %v, want it to name the unsupported driver", err)
	}
}

func TestSQLiteDSNDefaults(t *testing.T) {
	path, rawQuery, ok := strings.Cut(sqliteDSN("data/gatherings.db"), "?")
	if !ok || path != "data/gatherings.db" {
		t.Fatalf("path = %q (query present %v), want the file path kept", path, ok)
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatalf("parse query: %v", err)
	}
	want := []string{"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)"}
	if !slices.Equal(q["_pragma"], want) {
		t.Errorf("_pragma = %q, want %q", q["_pragma"], want)
	}
	if q.Get("_txlock") != "immediate" || q.Get("_time_format") != "sqlite" {
		t.Errorf("_txlock = %q, _time_format = %q, want immediate and sqlite", q.Get("_txlock"), q.Get("_time_format"))
	}
}

func TestSQLiteDSNKeepsExplicitSettings(t *testing.T) {
	dsn := sqliteDSN("file:g.db?_pragma=busy_timeout%3D100&_pragma=journal_mode(DELETE)&_txlock=deferred")
	_, rawQuery, _ := strings.Cut(dsn, "?")
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatalf("parse query: %v", err)
	}
	want := []string{"busy_timeout=100", "journal_mode(DELETE)", "foreign_keys(1)"}
	if !slices.Equal(q["_pragma"], want) {
		t.Errorf("_pragma = %q, want %q", q["_pragma"], want)
	}
	if q.Get("_txlock") != "deferred" {
		t.Errorf("_txlock = %q, want the explicit deferred kept", q.Get("_txlock"))
	}
}

// TestUniqueIndexNamingConvention pins the convention UniqueConstraint
// relies on to name SQLite's violations: every unique index is called
// uq_<table>_<columns in order>.
func TestUniqueIndexNamingConvention(t *testing.T) {
	for _, m := range allModels {
		s, err := schema.Parse(m, &sync.Map{}, schema.NamingStrategy{})
		if err != nil {
			t.Fatalf("parse %T: %v", m, err)
		}
		for _, idx := range s.ParseIndexes() {
			if idx.Class != "UNIQUE" {
				continue
			}
			var cols []string
			for _, f := range idx.Fields {
				cols = append(cols, f.DBName)
			}
			if want := "uq_" + s.Table + "_" + strings.Join(cols, "_"); idx.Name != want {
				t.Errorf("%s: unique index %q, want %q", s.Table, idx.Name, want)
			}
		}
	}
}

func TestSQLiteGeneratesUUIDPrimaryKeys(t *testing.T) {
	db := sqliteDB(t)

	acc := model.Account{Email: "a@example.com"}
	if err := db.Create(&acc).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if acc.ID == uuid.Nil || acc.ID.Version() != 4 {
		t.Fatalf("ID = %v, want a database-generated v4 UUID", acc.ID)
	}

	// A raw insert relies on the column default alone.
	if err := db.Exec("INSERT INTO accounts (email, created_at, updated_at) VALUES (?, datetime('now'), datetime('now'))", "b@example.com").Error; err != nil {
		t.Fatalf("raw insert: %v", err)
	}
	var raw model.Account
	if err := db.First(&raw, "email = ?", "b@example.com").Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if raw.ID == uuid.Nil || raw.ID == acc.ID {
		t.Fatalf("raw insert ID = %v, want a fresh UUID", raw.ID)
	}
}

func TestSQLiteMigrateTwice(t *testing.T) {
	db := sqliteDB(t)
	if err := db.AutoMigrate(allModels...); err != nil {
		t.Fatalf("second auto migrate: %v", err)
	}
}

func TestSQLiteUniqueConstraint(t *testing.T) {
	db := sqliteDB(t)

	owner := model.Account{Email: "owner@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create account: %v", err)
	}
	err := db.Create(&model.Account{Email: owner.Email}).Error
	if got := UniqueConstraint(err); got != "uq_accounts_email" {
		t.Errorf("duplicate email: UniqueConstraint = %q, want uq_accounts_email (err %v)", got, err)
	}
	if !IsUniqueViolation(err) {
		t.Errorf("duplicate email: IsUniqueViolation = false, want true")
	}

	err = db.Create(&model.Account{ID: owner.ID, Email: "other@example.com"}).Error
	if got := UniqueConstraint(err); got != "accounts_pkey" {
		t.Errorf("duplicate id: UniqueConstraint = %q, want accounts_pkey (err %v)", got, err)
	}

	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	first := model.Guest{GatheringID: g.ID, Name: "王小明", Account: "ACC001", Password: "PWD001"}
	if err := db.Create(&first).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	err = db.Create(&model.Guest{GatheringID: g.ID, Name: "王大明", Account: "ACC002", Password: first.Password}).Error
	if got := UniqueConstraint(err); got != "uq_gathering_guests_gathering_id_password" {
		t.Errorf("duplicate password: UniqueConstraint = %q, want uq_gathering_guests_gathering_id_password (err %v)", got, err)
	}

	if got := UniqueConstraint(nil); got != "" {
		t.Errorf("UniqueConstraint(nil) = %q, want empty", got)
	}
}

func TestSQLiteForeignKeys(t *testing.T) {
	db := sqliteDB(t)

	err := db.Create(&model.Gathering{OwnerID: uuid.New(), Name: "無主"}).Error
	if !IsForeignKeyViolation(err) {
		t.Fatalf("missing owner: IsForeignKeyViolation = false (err %v), want true", err)
	}
	if IsUniqueViolation(err) {
		t.Errorf("missing owner: IsUniqueViolation = true, want false")
	}

	// Foreign keys are on, so deleting a gathering cascades to its tables.
	owner := model.Account{Email: "owner@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create account: %v", err)
	}
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	if err := db.Create(&model.Table{GatheringID: g.ID, Name: "主桌", Seats: 10, Position: 1}).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Delete(&g).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}
	var tables int64
	if err := db.Model(&model.Table{}).Count(&tables).Error; err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 0 {
		t.Errorf("tables after deleting gathering = %d, want 0 (cascade)", tables)
	}
}

func TestSQLiteFileSizeCheck(t *testing.T) {
	db := sqliteDB(t)

	ok := model.File{Name: "a.txt", ContentType: "text/plain", Size: 3, Content: []byte("abc")}
	if err := db.Create(&ok).Error; err != nil {
		t.Fatalf("create matching file: %v", err)
	}
	bad := model.File{Name: "b.txt", ContentType: "text/plain", Size: 99, Content: []byte("abc")}
	if err := db.Create(&bad).Error; err == nil {
		t.Fatal("create file with wrong size: want the size check to reject it")
	}
}
