package gatherings

// This file serves the big screen (大屏) of one of the account's
// gatherings — the page the host projects during the event — and runs
// the lottery draw itself. The screen lists the prize tiers that are on
// stage — 等待抽獎 and 正在抽獎 — with no navigation and no controls;
// switching a tier's status on the prize management page is what puts it
// on the screen, and that page's 抽出一位 button is what draws: one
// guest, picked at random from those who have checked in and not won
// yet, recorded as a winner for the tier. A waiting tier is the
// announcement of the prize coming up, shown as a card that does not
// roll guest names; a tier being drawn rolls through the pool's names at
// random and shows the winners already drawn beneath, so the room sees
// that the draw is running and who has won. The screen follows all of
// that on its own: an SSE stream (/screen/events) pushes the tiers, the
// pool and the winners whenever they change, so nobody has to reload the
// projector.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// defaultScreenRefresh is how often an open screen (大屏) re-reads the tiers
// being drawn. The screen is projected and unattended, so it has to pick up
// the host's switches by itself; a couple of seconds keeps the stage in
// step without hammering the database.
const defaultScreenRefresh = 2 * time.Second

// registerScreenRoutes mounts the screen (大屏) routes on mux. They nest
// under /gatherings/{id} like the other host pages and reuse the {id}
// segment name the gathering routes already registered.
func (h *Handler) registerScreenRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/screen", h.screen)
	mux.HandleFunc("GET /gatherings/{id}/screen/events", h.screenEvents)
}

// screen renders the projected 大屏 view: the gathering's name and the tiers
// on stage — 等待抽獎 and 正在抽獎 — in draw order. Pending and drawn tiers
// stay off the screen so the audience only sees what is being handed out
// (or announced as coming up). While a tier is being drawn its card rolls
// through the checked-in guests' names, showing the audience that the draw
// is running; a waiting tier shows the prize without names.
func (h *Handler) screen(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	status, err := h.screenStatus(r.Context(), g.ID)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "screen", web.ScreenView{
		// The screen is projected, not operated: it carries no navigation
		// and no controls, only the prize being drawn.
		Nav:           web.Nav{Hidden: true},
		Gathering:     *g,
		Prizes:        status.Prizes,
		Drawing:       status.Drawing,
		Guests:        status.Guests,
		BackgroundURL: status.BackgroundURL,
		EventsURL:     screenPath(g.ID) + "/events",
	})
}

// screenEvents streams the screen's live part as Server-Sent Events: the
// initial state right away, then a new "draw" event whenever the tiers
// being drawn or the checked-in guest pool change. The browser page
// subscribes with EventSource, so a projected screen follows the prize
// management page and the door without a reload.
func (h *Handler) screenEvents(w http.ResponseWriter, r *http.Request) {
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
	// update re-reads the tiers and the guest pool and pushes the status
	// block only when it changed. It reports false once the stream can no
	// longer continue.
	update := func() bool {
		status, err := h.screenStatus(ctx, g.ID)
		if err != nil {
			return false
		}
		html, err := h.render.Fragment("screen", "screen-status", status)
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
	ticker := time.NewTicker(h.screenRefresh)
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

// stagedPrizes loads the tiers the screen (大屏) shows: the gathering's
// prizes whose status is 等待抽獎 or 正在抽獎, in draw order. Waiting tiers
// announce the prizes coming up; drawing tiers are the ones on stage.
func (h *Handler) stagedPrizes(ctx context.Context, gatheringID uuid.UUID) ([]model.Prize, error) {
	var prizes []model.Prize
	err := h.db.WithContext(ctx).
		Where("gathering_id = ? AND status IN ?", gatheringID, []model.PrizeStatus{model.PrizeWaiting, model.PrizeDrawing}).
		Order("position ASC, created_at ASC").
		Find(&prizes).Error
	return prizes, err
}

// screenStatus assembles the live part of the screen: the tiers on stage
// (等待抽獎／正在抽獎) with the winner names already drawn for each, and,
// while a tier is actually being drawn, the pool of guests a draw may still
// pick — checked in and not a winner yet — whose names its card rolls
// through. Waiting tiers are announced without names. The names are only
// loaded when a tier is being drawn, since waiting-only cards roll nothing.
func (h *Handler) screenStatus(ctx context.Context, gatheringID uuid.UUID) (web.ScreenStatusView, error) {
	prizeRows, err := h.stagedPrizes(ctx, gatheringID)
	if err != nil {
		return web.ScreenStatusView{}, err
	}
	staged := make([]web.StagedPrize, len(prizeRows))
	for i, prize := range prizeRows {
		staged[i] = web.StagedPrize{Prize: prize}
	}
	drawing := false
	for _, prize := range prizeRows {
		if prize.Status == model.PrizeDrawing {
			drawing = true
			break
		}
	}
	// Winners come along whenever tiers are staged: a tier switched back
	// to 等待抽獎 in the middle of its draw keeps the names drawn so far on
	// its card.
	if len(staged) > 0 {
		ids := make([]uuid.UUID, len(staged))
		for i, sp := range staged {
			ids[i] = sp.Prize.ID
		}
		var winners []model.Winner
		err = h.db.WithContext(ctx).
			Where("prize_id IN ?", ids).
			Order("created_at ASC, id ASC").
			Find(&winners).Error
		if err != nil {
			return web.ScreenStatusView{}, err
		}
		byPrize := make(map[uuid.UUID][]string)
		for _, winner := range winners {
			byPrize[winner.PrizeID] = append(byPrize[winner.PrizeID], winner.GuestName)
		}
		for i := range staged {
			staged[i].Winners = byPrize[staged[i].Prize.ID]
		}
	}
	var guests []string
	if drawing {
		pool, err := drawPool(h.db.WithContext(ctx), gatheringID)
		if err != nil {
			return web.ScreenStatusView{}, err
		}
		for _, guest := range pool {
			guests = append(guests, guest.Name)
		}
	}
	// The backdrop travels with the status block so the projected screen
	// picks up a background the host uploads mid-event on its next push.
	background, err := h.backgroundImageURL(ctx, gatheringID, model.GatheringImageDrawBackground)
	if err != nil {
		return web.ScreenStatusView{}, err
	}
	return web.ScreenStatusView{Prizes: staged, Guests: guests, Drawing: drawing, BackgroundURL: background}, nil
}

// drawPool lists the gathering's guests a draw may still pick: checked in
// at the door and not a winner of any tier yet (one win per guest is the
// raffle's rule). Ties are broken by name so the rendered fragment is
// stable and the SSE stream only pushes when something really changed.
func drawPool(db *gorm.DB, gatheringID uuid.UUID) ([]model.Guest, error) {
	// The already-won IDs are loaded first and fed back as a plain list:
	// GORM embeds a *gorm.DB subquery without the parentheses IN needs, so
	// a chained subquery here builds invalid SQL.
	var wonIDs []uuid.UUID
	err := db.Model(&model.Winner{}).
		Where("gathering_id = ? AND guest_id IS NOT NULL", gatheringID).
		Distinct().
		Pluck("guest_id", &wonIDs).Error
	if err != nil {
		return nil, err
	}
	pool := db.Model(&model.Guest{}).
		Where("gathering_id = ? AND checkin_at IS NOT NULL", gatheringID)
	if len(wonIDs) > 0 {
		pool = pool.Where("id NOT IN ?", wonIDs)
	}
	var guests []model.Guest
	err = pool.
		Order("checkin_at ASC, name ASC").
		Find(&guests).Error
	return guests, err
}

// screenPath is the screen (大屏) of one gathering.
func screenPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/screen"
}

// drawRefusal is why a draw was refused, carried back to the prize list as
// the ?draw= redirect parameter and shown there as a banner.
type drawRefusal string

const (
	// drawNotStaged: the tier is not 正在抽獎, so it is not on stage and
	// nothing may come out of it yet.
	drawNotStaged drawRefusal = "idle"
	// drawQuotaFull: the tier's records already cover its quota.
	drawQuotaFull drawRefusal = "full"
	// drawPoolEmpty: no checked-in guest is left who has not won yet.
	drawPoolEmpty drawRefusal = "empty"
)

// Error is the refusal's banner text on the prize list; it also makes the
// refusals travel as error values out of the draw transaction.
func (d drawRefusal) Error() string {
	switch d {
	case drawNotStaged:
		return "獎項須切換為「正在抽獎」才能抽出中獎者。"
	case drawQuotaFull:
		return "此獎項的名額已抽完。"
	case drawPoolEmpty:
		return "沒有可抽的賓客：賓客須已簽到，且中獎後不會再列入抽獎。"
	}
	return ""
}

// drawWinner runs one draw of a tier from the prize list's 抽出一位 button:
// it picks one guest uniformly at random from the pool — the gathering's
// guests who have checked in and have not won anything yet — and writes the
// winner record. The whole draw happens in one transaction with the tier
// locked, so two rapid clicks cannot hand out more winners than the tier's
// quota. A refusal (tier not 正在抽獎， quota exhausted, empty pool)
// redirects back to the prize list with a banner instead of drawing.
func (h *Handler) drawWinner(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	prize, ok := h.ownedPrize(w, r, acc, g)
	if !ok {
		return
	}
	// Only a tier the host has put on stage can be drawn: the screen must
	// be showing the roll before a winner may come out of it.
	if prize.Status != model.PrizeDrawing {
		h.redirectDrawRefused(w, r, g.ID, drawNotStaged)
		return
	}
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// Re-read and lock the tier inside the transaction so the quota
		// count below holds even when two draws race.
		var locked model.Prize
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, "id = ?", prize.ID).Error; err != nil {
			return err
		}
		var drawn int64
		if err := tx.Model(&model.Winner{}).
			Where("prize_id = ?", locked.ID).
			Count(&drawn).Error; err != nil {
			return err
		}
		if int(drawn) >= locked.Quantity {
			return drawQuotaFull
		}
		pool, err := drawPool(tx, g.ID)
		if err != nil {
			return err
		}
		if len(pool) == 0 {
			return drawPoolEmpty
		}
		// The pick is crypto-random: prizes are worth something, so the
		// draw must not be predictable the way a seeded math/rand is.
		i, err := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		if err != nil {
			return err
		}
		guest := pool[i.Int64()]
		winner := model.Winner{
			GatheringID: g.ID,
			PrizeID:     locked.ID,
			GuestID:     &guest.ID,
			GuestName:   guest.Name,
		}
		return tx.Create(&winner).Error
	})
	if err != nil {
		if refusal, ok := err.(drawRefusal); ok {
			h.redirectDrawRefused(w, r, g.ID, refusal)
			return
		}
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, prizesPath(g.ID), http.StatusSeeOther)
}

// deleteWinner cancels one winner record (重抽): the tier's quota counts the
// slot as open again and the guest returns to the pool for later draws.
func (h *Handler) deleteWinner(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	prize, ok := h.ownedPrize(w, r, acc, g)
	if !ok {
		return
	}
	winnerID, err := uuid.Parse(r.PathValue("winnerID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// The record is scoped through its tier and gathering, so a foreign
	// winner ID names nothing here and the delete simply affects no row.
	err = h.db.WithContext(r.Context()).
		Delete(&model.Winner{}, "id = ? AND prize_id = ? AND gathering_id = ?", winnerID, prize.ID, g.ID).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, prizesPath(g.ID), http.StatusSeeOther)
}

// redirectDrawRefused sends the host back to the prize list with the
// refusal's banner parameter.
func (h *Handler) redirectDrawRefused(w http.ResponseWriter, r *http.Request, gatheringID uuid.UUID, refusal drawRefusal) {
	http.Redirect(w, r, prizesPath(gatheringID)+"?draw="+string(refusal), http.StatusSeeOther)
}
