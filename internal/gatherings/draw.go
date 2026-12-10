package gatherings

// This file serves the big screen (大屏) of one of the account's
// gatherings — the page the host projects during the event — and runs
// the lottery draw itself. The screen shows only the prize tiers the host
// has switched to 正在抽獎, and only while the gathering itself is 抽獎中,
// with no navigation and no controls; switching the gathering's phase on the
// dashboard, or a tier's status on the prize management page, is what puts
// the draw on the screen,
// and that page's 抽出一位 button is what draws: one guest, picked at
// random from those who have checked in and not won yet, recorded as a
// winner for the tier. A tier being drawn rolls through the pool's names at
// random and shows the winners already drawn beneath, so the room sees that
// the draw is running and who has won. While no tier is 正在抽獎 the screen
// carries nothing but its backdrop, so the audience never sees a prize
// before the host puts it on stage. The screen follows all of that on its
// own: an SSE stream (/screen/events) pushes the tiers, the pool and the
// winners whenever they change, so nobody has to reload the projector. The
// same stream announces each guest who checks in at the door, so the room
// sees a bubble with their name pop up and fade while the party goes on.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"math/big"
	"net/http"
	"time"

	"github.com/google/uuid"
	qrcode "github.com/skip2/go-qrcode"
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

// screenQRImageSize is the pixel size of the check-in QR drawn on the 大屏.
// The corner card shows it a few hundred pixels wide, so 512 stays crisp on
// a retina projector while keeping the pushed fragment small.
const screenQRImageSize = 512

// registerScreenRoutes mounts the screen (大屏) routes on mux. They nest
// under /gatherings/{id} like the other host pages and reuse the {id}
// segment name the gathering routes already registered.
func (h *Handler) registerScreenRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/screen", h.screen)
	mux.HandleFunc("GET /gatherings/{id}/screen/events", h.screenEvents)
}

// screen renders the projected 大屏 view: the tiers being drawn — 正在抽獎 —
// in draw order, and nothing else. The draw appears only while the gathering
// itself is 抽獎中; in its other phases, and for every tier of another
// status, the screen stays off, and so does the gathering's name: the
// audience only sees what is actually being handed out at this moment; with
// no tier on stage the screen is just its backdrop. While a tier is being
// drawn its card rolls through the checked-in guests' names, showing the
// audience that the draw is running.
func (h *Handler) screen(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	status, err := h.screenStatus(r.Context(), g.ID, externalBaseURL(r))
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "screen", web.ScreenView{
		// The screen is projected, not operated: it carries no navigation
		// and no controls, only the prize being drawn.
		Nav:                 web.Nav{Hidden: true},
		Prizes:              status.Prizes,
		BackgroundURL:       status.BackgroundURL,
		QRCode:              status.QRCode,
		CheckinURL:          status.CheckinURL,
		TextColor:           g.TextColor,
		FireworksScale:      g.FireworksMultiplier(),
		FireworksSparks:     g.FireworksSparkCount(),
		FireworksSparkScale: g.FireworksSparkMultiplier(),
		EventsURL:           screenPath(g.ID) + "/events",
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
	// The 大屏簽到 QR the corner carries points at the door link of this
	// request's origin, like the printed poster does.
	base := externalBaseURL(r)

	// The stream announces the guests who check in from here on: everyone
	// already at the party is the door backlog and stays quiet, so opening
	// the screen mid-event does not replay the whole queue as bubbles.
	seen := make(map[uuid.UUID]bool)
	backlog, err := h.checkedInGuests(r.Context(), g.ID)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	for _, guest := range backlog {
		seen[guest.ID] = true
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
	// update re-reads the gathering's phase, the tiers, the guest pool and
	// the arrivals, pushes a "checkin" event per guest who just walked in,
	// and pushes the status block only when it changed. It reports false
	// once the stream can no longer continue.
	update := func() bool {
		status, err := h.screenStatus(ctx, g.ID, base)
		if err != nil {
			return false
		}
		html, err := h.render.Fragment("screen", "screen-status", status)
		if err != nil {
			return false
		}
		arrived, err := h.checkedInGuests(ctx, g.ID)
		if err != nil {
			return false
		}
		// emit writes one named event; it reports false once the stream
		// can no longer continue.
		emit := func(event string, data any) bool {
			payload, err := json.Marshal(data)
			if err != nil {
				return false
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
				return false
			}
			return true
		}
		wrote := false
		// Arrivals travel on their own event: with no tier on stage the
		// status block is only the backdrop and stays byte-identical as
		// guests keep checking in.
		for _, name := range newArrivals(arrived, seen) {
			if !emit("checkin", struct {
				Name string `json:"name"`
			}{Name: name}) {
				return false
			}
			wrote = true
		}
		if html != last {
			last = html
			if !emit("draw", struct {
				HTML string `json:"html"`
			}{HTML: html}) {
				return false
			}
			wrote = true
		}
		if !wrote {
			// An idle comment keeps intermediaries from closing a stream
			// that has nothing new to say.
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return false
			}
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

// checkedInGuests lists the guests who checked in at the door, in arrival
// order. The screen stream diffs the list between ticks to announce each
// new arrival — the bubble with the guest's name that pops up on the
// projector — so the room sees people trickling in.
func (h *Handler) checkedInGuests(ctx context.Context, gatheringID uuid.UUID) ([]model.Guest, error) {
	var guests []model.Guest
	err := h.db.WithContext(ctx).
		Select("id", "name", "checkin_at").
		Where("gathering_id = ? AND checkin_at IS NOT NULL", gatheringID).
		Order("checkin_at ASC, name ASC").
		Find(&guests).Error
	return guests, err
}

// newArrivals updates seen with the guests currently checked in and returns
// the names it had not recorded before — the arrivals the screen has not
// announced yet. A guest whose check-in the host undid drops out of seen,
// so checking them in again is announced again.
func newArrivals(arrived []model.Guest, seen map[uuid.UUID]bool) []string {
	present := make(map[uuid.UUID]bool, len(arrived))
	var names []string
	for _, guest := range arrived {
		present[guest.ID] = true
		if !seen[guest.ID] {
			names = append(names, guest.Name)
		}
	}
	for id := range seen {
		if !present[id] {
			delete(seen, id)
		}
	}
	for id := range present {
		seen[id] = true
	}
	return names
}

// drawingPrizes loads the tiers the screen (大屏) shows: the gathering's
// prizes whose status is 正在抽獎, in draw order. Everything else — waiting,
// pending, drawn — stays off the screen.
func (h *Handler) drawingPrizes(ctx context.Context, gatheringID uuid.UUID) ([]model.Prize, error) {
	var prizes []model.Prize
	err := h.db.WithContext(ctx).
		Where("gathering_id = ? AND status = ?", gatheringID, model.PrizeDrawing).
		Order("position ASC, created_at ASC").
		Find(&prizes).Error
	return prizes, err
}

// screenStatus assembles the live part of the screen: the tiers being drawn
// (正在抽獎) with the winner names already drawn for each, and per tier the
// pool of guests a draw may still pick — checked in, not a winner yet and,
// for a tier with a 限定群組, in that group — whose names its card rolls
// through. The draw goes on stage only while the
// gathering itself is 抽獎中 and at least one tier is 正在抽獎: in every
// other phase, or with no tier on stage, nothing is drawn and no name is
// loaded — the fragment is just the backdrop. The 大屏簽到 QR, when the host
// switched it on, is part of the backdrop: guests scan it at the door in
// every phase, not only while prizes are drawn.
func (h *Handler) screenStatus(ctx context.Context, gatheringID uuid.UUID, base string) (web.ScreenStatusView, error) {
	// The gathering's phase is re-read on every call — the stream asks
	// again on each tick — so the host switching the gathering to 抽獎中
	// puts the draw on the projector, and switching it away takes the
	// draw off, without anyone reloading the unattended screen. The QR
	// switch travels the same way.
	var g model.Gathering
	err := h.db.WithContext(ctx).Select("id", "status", "screen_qr_code").
		Take(&g, "id = ?", gatheringID).Error
	if err != nil {
		return web.ScreenStatusView{}, err
	}
	// The backdrop travels with the status block so the projected screen
	// picks up a background the host uploads mid-event on its next push.
	background, err := h.backgroundImageURL(ctx, gatheringID, model.GatheringImageDrawBackground)
	if err != nil {
		return web.ScreenStatusView{}, err
	}
	view := web.ScreenStatusView{BackgroundURL: background}
	// The QR is drawn before the phase gate: it belongs to the backdrop,
	// so switching the gathering out of 抽獎中 does not hide it.
	view.QRCode, view.CheckinURL, err = h.screenQRCode(ctx, &g, base)
	if err != nil {
		return web.ScreenStatusView{}, err
	}
	if g.Status != model.GatheringDrawing {
		return view, nil
	}
	prizeRows, err := h.drawingPrizes(ctx, gatheringID)
	if err != nil {
		return web.ScreenStatusView{}, err
	}
	staged, err := h.stagePrizes(ctx, gatheringID, prizeRows)
	if err != nil {
		return web.ScreenStatusView{}, err
	}
	view.Prizes = staged
	// The cards a random pick put on stage also carry the tiers still to
	// be drawn: the names their entrance rolls through before settling.
	if err := fillRandomNames(h.db.WithContext(ctx), gatheringID, staged); err != nil {
		return web.ScreenStatusView{}, err
	}
	return view, nil
}

// fillRandomNames gives every staged card carrying a random-pick nonce the
// names of the gathering's other tiers still to be drawn — the list the
// screen rolls through before it settles on the prize the pick landed on.
// The list is read in draw order, so the flash reads like the prize list.
func fillRandomNames(db *gorm.DB, gatheringID uuid.UUID, staged []web.StagedPrize) error {
	var picked bool
	for _, card := range staged {
		if card.Prize.RandomToken != "" {
			picked = true
			break
		}
	}
	if !picked {
		return nil
	}
	var prizes []model.Prize
	err := db.Select("id", "name").
		Where("gathering_id = ? AND status IN ?", gatheringID,
			[]model.PrizeStatus{model.PrizePending, model.PrizeWaiting}).
		Order("position ASC, created_at ASC, id ASC").
		Find(&prizes).Error
	if err != nil {
		return err
	}
	names := make([]string, len(prizes))
	for i, prize := range prizes {
		names[i] = prize.Name
	}
	for i := range staged {
		if staged[i].Prize.RandomToken != "" {
			staged[i].RandomNames = names
		}
	}
	return nil
}

// screenQRCode builds the 大屏簽到 QR the screen shows in its corner when the
// host switched it on: the same door link the printed poster carries, drawn
// as an image data URI so it travels inside the pushed fragment. It returns
// blanks when the switch is off, so the corner stays empty.
func (h *Handler) screenQRCode(ctx context.Context, g *model.Gathering, base string) (template.URL, string, error) {
	if !g.ScreenQRCode {
		return "", "", nil
	}
	// Reuses the gathering's door key — issuing one when it has none yet —
	// so the projector, the printed poster and the check-in page all send
	// guests to the same link.
	key, err := h.gatheringKey(ctx, g)
	if err != nil {
		return "", "", err
	}
	link := base + "/checkin/" + key
	png, err := qrcode.Encode(link, qrcode.Medium, screenQRImageSize)
	if err != nil {
		return "", "", err
	}
	return template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png)), link, nil
}

// stagePrizes pairs each tier being drawn with the winner names already
// drawn for it, in draw order, and with the names of the guests a draw of
// that tier may still pick. Each tier has a pool of its own: a tier with a
// 限定群組 only rolls through, and only draws from, that group's members.
// The group's name travels along so the host sees whom the tier is for.
func (h *Handler) stagePrizes(ctx context.Context, gatheringID uuid.UUID, prizes []model.Prize) ([]web.StagedPrize, error) {
	staged := make([]web.StagedPrize, len(prizes))
	if len(prizes) == 0 {
		return staged, nil
	}
	ids := make([]uuid.UUID, len(prizes))
	var groupIDs []uuid.UUID
	for i, prize := range prizes {
		staged[i] = web.StagedPrize{Prize: prize}
		ids[i] = prize.ID
		if prize.GroupID != nil {
			groupIDs = append(groupIDs, *prize.GroupID)
		}
	}
	db := h.db.WithContext(ctx)
	var winners []model.Winner
	err := db.Where("prize_id IN ?", ids).
		Order("created_at ASC, id ASC").
		Find(&winners).Error
	if err != nil {
		return nil, err
	}
	byPrize := make(map[uuid.UUID][]web.WinnerLabel)
	for _, winner := range winners {
		byPrize[winner.PrizeID] = append(byPrize[winner.PrizeID], web.WinnerLabel{
			Name:    winner.GuestName,
			Account: winner.GuestAccount,
		})
	}
	groupNames, err := guestGroupNames(db, gatheringID, groupIDs)
	if err != nil {
		return nil, err
	}
	// Tiers sharing a restriction — or none — share one pool query.
	pools := make(map[uuid.UUID][]string)
	for i := range staged {
		staged[i].Winners = byPrize[staged[i].Prize.ID]
		group := staged[i].Prize.GroupID
		key := uuid.Nil
		if group != nil {
			key = *group
			staged[i].GroupName = groupNames[key]
		}
		names, ok := pools[key]
		if !ok {
			pool, err := drawPool(db, gatheringID, group)
			if err != nil {
				return nil, err
			}
			names = make([]string, len(pool))
			for j, guest := range pool {
				names[j] = guest.Name
			}
			pools[key] = names
		}
		staged[i].Pool = names
	}
	return staged, nil
}

// guestGroupNames maps the given guest groups of the gathering to their
// names. A group deleted meanwhile is simply missing from the map.
func guestGroupNames(db *gorm.DB, gatheringID uuid.UUID, groupIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	names := make(map[uuid.UUID]string, len(groupIDs))
	if len(groupIDs) == 0 {
		return names, nil
	}
	var groups []model.GuestGroup
	err := db.Select("id", "name").
		Where("gathering_id = ? AND id IN ?", gatheringID, groupIDs).
		Find(&groups).Error
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		names[group.ID] = group.Name
	}
	return names, nil
}

// drawPool lists the gathering's guests a draw may still pick: checked in
// at the door and not a winner of any tier yet (one win per guest is the
// raffle's rule). A non-nil groupID narrows the pool to that guest group's
// members — the tier's 限定群組 — while nil leaves it open to everyone.
// Ties are broken by name so the rendered fragment is stable and the SSE
// stream only pushes when something really changed.
func drawPool(db *gorm.DB, gatheringID uuid.UUID, groupID *uuid.UUID) ([]model.Guest, error) {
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
	if groupID != nil {
		// A plain SQL subquery carries its own parentheses, unlike the
		// chained *gorm.DB one above.
		pool = pool.Where("id IN (SELECT guest_id FROM gathering_guest_group_members WHERE group_id = ?)", *groupID)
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
	// drawGroupPoolEmpty: the tier is limited to a guest group (限定群組)
	// and none of its members is checked in without a win yet.
	drawGroupPoolEmpty drawRefusal = "group-empty"
	// drawGroupMissing: the group picked on the draw control page is not
	// (or no longer) one of the gathering's guest groups.
	drawGroupMissing drawRefusal = "group-missing"
	// drawGroupUnset: the tier is drawn by group (群組) and the host has
	// not picked its group on the draw control page yet.
	drawGroupUnset drawRefusal = "group-unset"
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
	case drawGroupPoolEmpty:
		return "此獎項限定群組內沒有可抽的賓客：群組成員須已簽到，且中獎後不會再列入抽獎。"
	case drawGroupMissing:
		return "找不到所選的群組，請重新選擇。"
	case drawGroupUnset:
		return "此獎項為群組抽獎，請先選擇群組再抽獎。"
	case errNextNone:
		return "沒有其他可抽的獎項了：獎項都抽完了，或剩下的獎項沒有可抽的賓客。"
	}
	return ""
}

// drawWinner runs one draw of a tier from the prize list's or the draw
// control page's 抽出一位 button, then sends the host back to the page the
// button sat on. Either page's fetch call (Accept: application/json) is
// answered with the refreshed body of that page instead, so neither
// reloads; a plain form post keeps the redirect. A refusal (tier not
// 正在抽獎， quota exhausted, empty pool) comes back as the banner rather
// than drawing.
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
		h.drawControlResult(w, r, acc, g, drawNotStaged)
		return
	}
	err := h.drawOne(r.Context(), g, prize)
	if err != nil {
		if refusal, ok := err.(drawRefusal); ok {
			h.drawControlResult(w, r, acc, g, refusal)
			return
		}
		h.serverError(w, r, acc)
		return
	}
	h.drawControlResult(w, r, acc, g, "")
}

// drawOne draws one winner for the tier: it picks one guest uniformly at
// random from the pool — the gathering's guests who have checked in and
// have not won anything yet, narrowed to the members of the tier's
// 限定群組 when it has one — and writes the winner record. The whole draw
// happens in one transaction with the tier locked, so two rapid clicks
// cannot hand out more winners than the tier's quota. A refusal comes back
// as a drawRefusal error.
//
// A 群組 tier's group covers one round only: it is cleared together with
// the winner record, so the next draw of the tier starts with no group
// picked and the host chooses whom it goes to again. A 普通 tier's
// 限定群組 is a standing restriction set on the prize form, so it stays
// put.
func (h *Handler) drawOne(ctx context.Context, g *model.Gathering, prize *model.Prize) error {
	return h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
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
		// A 群組 tier draws from its group only: without one picked yet
		// there is nothing to draw from.
		if locked.DrawMethod == model.PrizeDrawGroup && locked.GroupID == nil {
			return drawGroupUnset
		}
		// The restriction is read off the locked row, so a tier the host
		// re-assigned meanwhile draws from its current group.
		pool, err := drawPool(tx, g.ID, locked.GroupID)
		if err != nil {
			return err
		}
		if len(pool) == 0 {
			if locked.GroupID != nil {
				return drawGroupPoolEmpty
			}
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
			GatheringID:  g.ID,
			PrizeID:      locked.ID,
			GuestID:      &guest.ID,
			GuestName:    guest.Name,
			GuestAccount: guest.Account,
		}
		if err := tx.Create(&winner).Error; err != nil {
			return err
		}
		// The 群組 tier's group is spent with the draw it was picked for:
		// clearing it makes the next round start with no group, so the
		// host has to pick whom the next winner comes from.
		if locked.DrawMethod != model.PrizeDrawGroup {
			return nil
		}
		return tx.Model(&model.Prize{}).Where("id = ?", locked.ID).
			Update("group_id", nil).Error
	})
}

// deleteWinner cancels one winner record (重抽): the tier's quota counts the
// slot as open again and the guest returns to the pool for later draws.
// The prize list's ✕ calls it over the API and swaps the refreshed list
// in place; a plain form post lands back on the list.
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
	h.prizesResult(w, r, acc, g, "")
}

// redirectDrawRefused sends the host back to the page the draw came from —
// the prize list or the draw control page — with the refusal's banner
// parameter.
func (h *Handler) redirectDrawRefused(w http.ResponseWriter, r *http.Request, gatheringID uuid.UUID, refusal drawRefusal) {
	http.Redirect(w, r, drawReturnPath(r, gatheringID)+"?draw="+string(refusal), http.StatusSeeOther)
}
