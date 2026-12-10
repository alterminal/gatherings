package health

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gatherings/internal/database"
)

// openDB returns a working SQLite database, the cheap driver the rest of
// the suite uses when TEST_DATABASE_DRIVER=sqlite.
func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := database.Open(database.SQLite, filepath.Join(t.TempDir(), "health.db"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// get calls path through the handler's own mux, so the test covers the
// route registration as well as the handler.
func get(t *testing.T, h *Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	h.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHealthzReportsLive(t *testing.T) {
	rec := get(t, NewHandler(openDB(t)), "/healthz")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "ok" {
		t.Errorf("body = %q, want %q", body, "ok")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want %q", got, "no-store")
	}
}

// A dead database must not fail liveness: restarting the process would not
// fix it, and a restart loop during an outage makes recovery slower.
func TestHealthzIgnoresDatabase(t *testing.T) {
	h := newHandler(func(context.Context) error {
		return errors.New("connection refused")
	})

	rec := get(t, h, "/healthz")

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d even with a failing database", rec.Code, http.StatusOK)
	}
}

func TestReadyzReportsReady(t *testing.T) {
	rec := get(t, NewHandler(openDB(t)), "/readyz")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body %q)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if body := strings.TrimSpace(rec.Body.String()); body != "ok" {
		t.Errorf("body = %q, want %q", body, "ok")
	}
}

// Readiness has to go 503 the moment the database is gone, or the Service
// keeps routing traffic to a pod that cannot serve it.
func TestReadyzFailsWhenDatabaseIsDown(t *testing.T) {
	db := openDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	rec := get(t, NewHandler(db), "/readyz")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "database unavailable") {
		t.Errorf("body = %q, want it to name the failing dependency", body)
	}
	// Driver errors carry hosts and usernames; the probe body must not.
	for _, leak := range []string{"postgres://", "sqlite", "health.db", "unable to open"} {
		if strings.Contains(body, leak) {
			t.Errorf("body %q leaks the connection detail %q", body, leak)
		}
	}
}

// A handler resolved from a pool that has gone away still answers liveness,
// so the container is not killed while the database recovers.
func TestHandlerOnClosedPool(t *testing.T) {
	db := openDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	h := NewHandler(db)

	if rec := get(t, h, "/healthz"); rec.Code != http.StatusOK {
		t.Errorf("healthz status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec := get(t, h, "/readyz"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("readyz status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

// Only GET is routed: a probe that somehow POSTs gets 405 rather than a
// rendered page.
func TestProbesRejectOtherMethods(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(openDB(t)).Register(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/readyz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /readyz = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}
