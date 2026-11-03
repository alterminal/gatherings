package gatherings

// This file serves the draw screen (抽獎大屏) of one of the account's
// gatherings: the page the host projects during the lottery. It lists only
// the prize tiers currently being drawn, with no navigation and no controls
// — switching a tier to 正在抽獎 on the prize management page is what puts it
// on the screen. The screen follows those switches on its own: an SSE
// stream (/draw/events) pushes the current tiers whenever they change, so
// nobody has to reload the projector.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// defaultDrawRefresh is how often an open draw screen re-reads the tiers
// being drawn. The screen is projected and unattended, so it has to pick up
// the host's switches by itself; a couple of seconds keeps the stage in
// step without hammering the database.
const defaultDrawRefresh = 2 * time.Second

// registerDrawRoutes mounts the draw screen routes on mux. They nest under
// /gatherings/{id} like the other host pages and reuse the {id} segment
// name the gathering routes already registered.
func (h *Handler) registerDrawRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/draw", h.drawScreen)
	mux.HandleFunc("GET /gatherings/{id}/draw/events", h.drawEvents)
}

// drawScreen renders the projected lottery view: the gathering's name and
// the tiers whose status is 正在抽獎, in draw order. Pending and drawn tiers
// stay off the screen so the audience only sees the prize being handed out.
func (h *Handler) drawScreen(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	prizes, err := h.drawingPrizes(r.Context(), g.ID)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "draw", web.DrawView{
		// The screen is projected, not operated: it carries no navigation
		// and no controls, only the prize being drawn.
		Nav:       web.Nav{Hidden: true},
		Gathering: *g,
		Prizes:    prizes,
		EventsURL: drawPath(g.ID) + "/events",
	})
}

// drawEvents streams the draw screen's live part as Server-Sent Events: the
// initial state right away, then a new "draw" event whenever the tiers
// being drawn change. The browser page subscribes with EventSource, so a
// projected screen follows the prize management page without a reload.
func (h *Handler) drawEvents(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		h.serverError(w, r, acc)
		return
	}

	// An event stream must not be buffered: each write has to reach the
	// screen as it happens.
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	ctx := r.Context()
	last := ""
	// update re-reads the tiers and pushes the status block only when it
	// changed. It reports false once the stream can no longer continue.
	update := func() bool {
		prizes, err := h.drawingPrizes(ctx, g.ID)
		if err != nil {
			return false
		}
		html, err := h.render.Fragment("draw", "draw-status", web.DrawStatusView{Prizes: prizes})
		if err != nil {
			return false
		}
		if html == last {
			// An idle comment keeps intermediaries from closing a stream
			// that has nothing new to say.
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return false
			}
			flusher.Flush()
			return true
		}
		last = html
		payload, err := json.Marshal(struct {
			HTML string `json:"html"`
		}{HTML: html})
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "event: draw\ndata: %s\n\n", payload); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !update() {
		return
	}
	ticker := time.NewTicker(h.drawRefresh)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !update() {
				return
			}
		}
	}
}

// drawingPrizes loads the tiers the draw screen shows: the gathering's
// prizes whose status is 正在抽獎, in draw order.
func (h *Handler) drawingPrizes(ctx context.Context, gatheringID uuid.UUID) ([]model.Prize, error) {
	var prizes []model.Prize
	err := h.db.WithContext(ctx).
		Where("gathering_id = ? AND status = ?", gatheringID, model.PrizeDrawing).
		Order("position ASC, created_at ASC").
		Find(&prizes).Error
	return prizes, err
}

// drawPath is the draw screen of one gathering.
func drawPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/draw"
}
