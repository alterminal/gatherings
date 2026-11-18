// Package database opens the application's GORM connection for the
// configured driver — PostgreSQL or SQLite — and smooths over the
// differences between the two that the rest of the code would otherwise
// have to know about: per-connection SQLite settings, the
// gen_random_uuid() column default the models rely on, and how each
// driver reports constraint violations.
package database

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	gosqlite "github.com/glebarez/go-sqlite"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	sqlite3 "modernc.org/sqlite/lib"
)

// The supported driver names, as written in DATABASE_DRIVER.
const (
	Postgres = "postgres"
	SQLite   = "sqlite"
)

// Drivers lists the supported driver names, the default first.
var Drivers = []string{Postgres, SQLite}

func init() {
	// The models default their UUID primary keys to gen_random_uuid(),
	// which PostgreSQL has built in. SQLite gets a same-named function so
	// the column default (and any raw insert relying on it) works there
	// too; it is registered for every connection the driver opens.
	gosqlite.MustRegisterScalarFunction("gen_random_uuid", 0,
		func(*gosqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			return uuid.NewString(), nil
		})
}

// Open connects to the database through the named driver. For PostgreSQL
// dsn is a connection URL, e.g. "postgres://user:pass@host:5432/db"; for
// SQLite it is a file path, e.g. "gatherings.db", optionally followed by
// driver query parameters (see sqliteDSN).
func Open(driverName, dsn string, cfg *gorm.Config) (*gorm.DB, error) {
	switch driverName {
	case Postgres:
		return gorm.Open(postgres.Open(dsn), cfg)
	case SQLite:
		return gorm.Open(sqlite.Open(sqliteDSN(dsn)), cfg)
	default:
		return nil, fmt.Errorf("unsupported database driver %q (want one of %s)",
			driverName, strings.Join(Drivers, ", "))
	}
}

// sqlitePragmaDefaults are the PRAGMAs every SQLite connection runs
// unless the DSN already sets them:
//
//   - busy_timeout: wait for a competing writer instead of failing at once
//     with SQLITE_BUSY; listed first so it already applies while switching
//     the journal mode.
//   - foreign_keys: SQLite ignores foreign keys unless asked, and the
//     schema relies on ON DELETE CASCADE / SET NULL.
//   - journal_mode WAL: readers (the SSE screens polling every few seconds)
//     do not block the writer and vice versa.
var sqlitePragmaDefaults = []struct{ name, pragma string }{
	{"busy_timeout", "busy_timeout(5000)"},
	{"foreign_keys", "foreign_keys(1)"},
	{"journal_mode", "journal_mode(WAL)"},
}

// sqliteParamDefaults are the driver parameters set unless the DSN already
// sets them:
//
//   - _txlock=immediate: transactions take the write lock at BEGIN. SQLite
//     has no SELECT ... FOR UPDATE (the dialector drops the clause), so
//     this is what serializes the read-then-write transactions such as a
//     draw; a deferred transaction upgrading to a writer later could fail
//     with SQLITE_BUSY instead of waiting.
//   - _time_format=sqlite: store times as "2006-01-02 15:04:05.999999999-07:00",
//     which sorts correctly as text and is understood by SQLite's date
//     functions.
var sqliteParamDefaults = []struct{ key, value string }{
	{"_txlock", "immediate"},
	{"_time_format", "sqlite"},
}

// sqliteDSN adds the default connection settings to a SQLite DSN. A DSN
// whose query string cannot be parsed is returned unchanged so the driver
// reports the problem.
func sqliteDSN(dsn string) string {
	path, rawQuery, _ := strings.Cut(dsn, "?")
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return dsn
	}

	set := make(map[string]bool)
	for _, p := range q["_pragma"] {
		name, _, _ := strings.Cut(p, "(")
		name, _, _ = strings.Cut(name, "=")
		set[strings.ToLower(strings.TrimSpace(name))] = true
	}
	for _, d := range sqlitePragmaDefaults {
		if !set[d.name] {
			q.Add("_pragma", d.pragma)
		}
	}
	for _, d := range sqliteParamDefaults {
		if !q.Has(d.key) {
			q.Set(d.key, d.value)
		}
	}
	return path + "?" + q.Encode()
}

// sqliteUniqueColumns matches the column list of SQLite's unique-violation
// message, e.g. "UNIQUE constraint failed: gathering_guests.gathering_id,
// gathering_guests.account".
var sqliteUniqueColumns = regexp.MustCompile(`UNIQUE constraint failed: (\w+\.\w+(?:, \w+\.\w+)*)`)

// UniqueConstraint returns the name of the unique constraint err violated,
// or "" when err is nil or not a unique violation.
//
// PostgreSQL reports the constraint name itself. SQLite reports only the
// table and columns, so the name is rebuilt from them following the
// schema's naming convention — "uq_<table>_<column>_<column>…" for unique
// indexes, PostgreSQL's "<table>_pkey" for primary keys — which keeps
// callers comparing against index names driver-agnostic.
func UniqueConstraint(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "23505" {
			return pgErr.ConstraintName
		}
		return ""
	}

	var liteErr *gosqlite.Error
	if !errors.As(err, &liteErr) {
		return ""
	}
	code := liteErr.Code()
	if code != sqlite3.SQLITE_CONSTRAINT_UNIQUE && code != sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return ""
	}
	m := sqliteUniqueColumns.FindStringSubmatch(liteErr.Error())
	if m == nil {
		// Still a unique violation, just not one a caller can tell apart.
		return "unknown"
	}
	var table string
	var columns []string
	for _, qualified := range strings.Split(m[1], ", ") {
		table, _, _ = strings.Cut(qualified, ".")
		columns = append(columns, qualified[len(table)+1:])
	}
	if code == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return table + "_pkey"
	}
	return "uq_" + table + "_" + strings.Join(columns, "_")
}

// IsUniqueViolation reports whether err is a unique-constraint failure on
// either driver (PostgreSQL 23505, SQLite SQLITE_CONSTRAINT_UNIQUE or
// SQLITE_CONSTRAINT_PRIMARYKEY).
func IsUniqueViolation(err error) bool {
	return UniqueConstraint(err) != ""
}

// IsForeignKeyViolation reports whether err is a foreign-key failure on
// either driver (PostgreSQL 23503, SQLite SQLITE_CONSTRAINT_FOREIGNKEY).
func IsForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23503"
	}
	var liteErr *gosqlite.Error
	return errors.As(err, &liteErr) && liteErr.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
}
