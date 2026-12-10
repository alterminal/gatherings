// Package health serves the two endpoints Kubernetes probes: /healthz for
// liveness and /readyz for readiness. They answer the two questions the
// kubelet asks separately, and mixing them up is what makes a database
// hiccup restart a healthy process:
//
//   - /healthz (liveness) only says the process is up and serving HTTP. It
//     deliberately touches nothing external, so a slow or unreachable
//     database can never get the container killed and restarted.
//   - /readyz (readiness) pings the database. Failing it takes the pod out
//     of the Service's endpoints — traffic stops — but leaves the process
//     running to recover on its own when the database comes back.
package health

import (
	"context"
	"log"
	"net/http"
	"time"

	"gorm.io/gorm"
)

// readyTimeout bounds the readiness database ping. Kubernetes gives the
// probe one second by default; a ping that outlives that is a failure
// anyway, but the request context is what the driver honours, so it has
// to be bounded here too.
const readyTimeout = 2 * time.Second

// Handler serves the probe endpoints.
type Handler struct {
	// ping is the database ping; a nil ping means readiness always
	// succeeds (no database to wait for).
	ping func(ctx context.Context) error
}

// NewHandler wires the probes to the application database. The *sql.DB
// pool is resolved once here so the probe path stays cheap: gorm.DB.DB()
// takes a mutex on every call, and readiness runs every few seconds.
func NewHandler(db *gorm.DB) *Handler {
	sqlDB, err := db.DB()
	if err != nil {
		// The connection was handed to gorm but its pool cannot be
		// reached; report every readiness probe as failing rather than
		// pretending the app can serve.
		return newHandler(func(context.Context) error { return err })
	}
	return newHandler(sqlDB.PingContext)
}

func newHandler(ping func(ctx context.Context) error) *Handler {
	return &Handler{ping: ping}
}

// Register mounts the probe endpoints on mux. Both are anonymous and cost
// nothing worth rate limiting: the kubelet is the only caller.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", h.live)
	mux.HandleFunc("GET /readyz", h.ready)
}

// live answers 200 as long as the process can answer at all, which is the
// only thing a restart fixes. The body is a fixed string so a probe cannot
// be fooled by a redirect to a login page.
func (h *Handler) live(w http.ResponseWriter, _ *http.Request) {
	writePlain(w, http.StatusOK, "ok")
}

// ready answers 200 only when the database answers a ping, 503 otherwise.
// The failure body names the dependency but not the connection string:
// error strings from the drivers can carry hosts and usernames.
func (h *Handler) ready(w http.ResponseWriter, r *http.Request) {
	if h.ping == nil {
		writePlain(w, http.StatusOK, "ok")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
	defer cancel()
	if err := h.ping(ctx); err != nil {
		// Log the detail for operators; keep it out of the response.
		log.Printf("readiness: database ping failed: %v", err)
		writePlain(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writePlain(w, http.StatusOK, "ok")
}

func writePlain(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// A probe result is about this instant; a cached 200 would keep a pod
	// in the endpoints after it stopped being able to serve.
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body + "\n"))
}
