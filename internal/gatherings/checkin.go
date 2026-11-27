package gatherings

// This file serves the guest-facing self check-in page that a gathering's
// check-in key opens (/checkin/{key}): the event's information, plus the
// account and password each guest received from the host, which together
// check exactly one guest of that gathering in. Guests are entries on an
// invite list, not application accounts, so the page lives outside the
// signed-in area — but once a guest's credentials check out they get their
// own lightweight session (a guest JWT in a /checkin-scoped cookie), and
// re-opening the link shows their checked-in card without typing the pair
// again. Check-ins are only recorded while the gathering runs (status
// started or drawing): the poster QR is printable long before the event,
// so the page refuses early — and post-end — submissions instead of
// recording them.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// Messages for the check-in page's failed submissions.
const (
	checkinBadCredsMsg   = "帳號或密碼不正確，請確認後再試一次。"
	checkinNotStartedMsg = "活動尚未開始，暫時無法簽到。"
	checkinEndedMsg      = "活動已結束，無法簽到。"
)

// checkinBlankMsg asks for both credential fields. With the default
// labels it keeps the page's original wording; once the host renames
// either field it asks for what the page actually shows.
func checkinBlankMsg(g *model.Gathering) string {
	if g.CheckinAccountLabel == "" && g.CheckinPasswordLabel == "" {
		return "請輸入簽到帳號與密碼。"
	}
	return "請輸入" + g.CheckinAccountFieldLabel() + "與" + g.CheckinPasswordFieldLabel() + "。"
}

// checkinClosedMsg reports why the gathering cannot take check-ins right
// now, or "" while it can: a guest may check in while the event runs,
// including its drawing phase. The host flips the status from the
// dashboard, so before the start the door QR is already in the wild but
// must not record arrivals, and after the end it is too late to.
func checkinClosedMsg(g *model.Gathering) string {
	switch g.Status {
	case model.GatheringStarted, model.GatheringDrawing:
		return ""
	case model.GatheringEnded:
		return checkinEndedMsg
	default:
		return checkinNotStartedMsg
	}
}

// registerCheckinRoutes mounts the guest self check-in routes on mux. They
// live at the top level rather than under /gatherings because a check-in
// key is globally unique and resolves to one gathering by itself — the
// poster's QR code carries only the key, no gathering ID.
func (h *Handler) registerCheckinRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /checkin/{key}", h.checkinForm)
	mux.HandleFunc("POST /checkin/{key}", h.checkinSubmit)
	mux.HandleFunc("POST /checkin/{key}/logout", h.checkinLogout)
}

// gatheringByKey resolves the URL's check-in key to the gathering whose
// door it opens. An unknown key renders the page's not-found card with a
// plain 404 — the same policy as the management pages, so probing keys
// learns nothing about which ones exist.
func (h *Handler) gatheringByKey(w http.ResponseWriter, r *http.Request) (*model.Gathering, bool) {
	var ck model.CheckinKey
	err := h.db.WithContext(r.Context()).
		Preload("Gathering").
		First(&ck, "key = ?", r.PathValue("key")).Error
	switch {
	case err == nil:
		return &ck.Gathering, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		h.render.Render(w, http.StatusNotFound, "checkin", web.CheckinView{
			Nav:      web.Nav{Hidden: true},
			NotFound: true,
		})
		return nil, false
	default:
		h.serverError(w, r, nil)
		return nil, false
	}
}

// sessionGuest resolves the guest the request's guest session names,
// within the gathering the key opened. It returns nil (with ok true) when
// there is no usable session — no cookie, a foreign event's token, or a
// guest since deleted — and the caller falls back to the credential form;
// ok false means the error page is already rendered.
func (h *Handler) sessionGuest(w http.ResponseWriter, r *http.Request, g *model.Gathering) (*model.Guest, bool) {
	id := h.sessions.GuestID(r)
	if id == uuid.Nil {
		return nil, true
	}
	var guest model.Guest
	err := h.db.WithContext(r.Context()).
		First(&guest, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &guest, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		return nil, true
	default:
		h.serverError(w, r, nil)
		return nil, false
	}
}

// checkinForm renders the check-in page for one key: the gathering's
// information so the guest can confirm they are at the right event, and
// the account and password form. The key names the event, not any
// individual — the page shows nothing about the guest list until the
// credentials check out. A guest this browser already checked in as (their
// cookie verifies and still names a guest of this event) goes straight to
// their card, which is what keeps them signed in across re-visits — the
// recorded fact is shown again whatever the event's state. A session guest
// whose check-in the host undid re-checks in only while the event runs;
// visiting before the start or after the end holds them at the form with
// the reason.
func (h *Handler) checkinForm(w http.ResponseWriter, r *http.Request) {
	g, ok := h.gatheringByKey(w, r)
	if !ok {
		return
	}
	guest, ok := h.sessionGuest(w, r, g)
	if !ok {
		return
	}
	view := web.CheckinView{
		Nav:       web.Nav{Hidden: true},
		Key:       r.PathValue("key"),
		Gathering: *g,
	}
	if guest != nil {
		closed := checkinClosedMsg(g)
		if guest.CheckinAt != nil || closed == "" {
			h.completeCheckin(w, r, g, guest)
			return
		}
		view.Error = closed
	}
	h.render.Render(w, http.StatusOK, "checkin", view)
}

// checkinSubmit checks a guest in with the account and password from the
// form. The key opened the event's door; the credentials say who walked
// through it — within the gathering they name exactly one guest, so every
// guest scans the same poster QR and types their own pair. On success the
// guest also gets their session token, so re-opening the link keeps them
// signed in without the pair again. A guest who is already checked in
// keeps their original time, matching the host-operated toggle on the
// guest list. Submissions are taken only while the gathering runs: a
// closed door is reported before the credentials are even read, and no
// guest session starts.
func (h *Handler) checkinSubmit(w http.ResponseWriter, r *http.Request) {
	g, ok := h.gatheringByKey(w, r)
	if !ok {
		return
	}
	view := web.CheckinView{Nav: web.Nav{Hidden: true}, Key: r.PathValue("key"), Gathering: *g}
	view.Account = strings.TrimSpace(r.FormValue("account"))
	password := strings.TrimSpace(r.FormValue("password"))
	if msg := checkinClosedMsg(g); msg != "" {
		view.Error = msg
		h.render.Render(w, http.StatusUnprocessableEntity, "checkin", view)
		return
	}
	if view.Account == "" || password == "" {
		view.Error = checkinBlankMsg(g)
		h.render.Render(w, http.StatusUnprocessableEntity, "checkin", view)
		return
	}

	var guest model.Guest
	err := h.db.WithContext(r.Context()).
		First(&guest, "gathering_id = ? AND account = ? AND password = ?", g.ID, view.Account, password).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		view.Error = checkinBadCredsMsg
		h.render.Render(w, http.StatusUnprocessableEntity, "checkin", view)
	case err != nil:
		h.serverError(w, r, nil)
	default:
		if err := h.sessions.GuestSignIn(w, r, guest.ID); err != nil {
			h.serverError(w, r, nil)
			return
		}
		h.completeCheckin(w, r, g, &guest)
	}
}

// completeCheckin finishes a check-in for a guest the request already
// named — by credentials just submitted, or by the guest session a
// re-visit presented — and renders the success card. It writes checkin_at
// only when absent so a repeat keeps the original time; the card then
// reports the earlier state instead of claiming a fresh check-in. The
// card also names the table the host seated the guest at, if any.
func (h *Handler) completeCheckin(w http.ResponseWriter, r *http.Request, g *model.Gathering, guest *model.Guest) {
	view := web.CheckinView{
		Nav:       web.Nav{Hidden: true},
		Key:       r.PathValue("key"),
		Gathering: *g,
		Guest:     guest,
	}
	view.AlreadyCheckedIn = guest.CheckinAt != nil
	if guest.TableID != nil {
		// Scoped to the gathering so a stale or foreign table reference
		// shows the unseated card instead of another event's table name.
		var table model.Table
		err := h.db.WithContext(r.Context()).
			First(&table, "id = ? AND gathering_id = ?", *guest.TableID, g.ID).Error
		switch {
		case err == nil:
			view.TableName = table.Name
		case !errors.Is(err, gorm.ErrRecordNotFound):
			h.serverError(w, r, nil)
			return
		}
	}
	if !view.AlreadyCheckedIn {
		now := time.Now()
		if err := h.db.WithContext(r.Context()).
			Model(guest).Update("checkin_at", now).Error; err != nil {
			h.serverError(w, r, nil)
			return
		}
		guest.CheckinAt = &now
	}
	h.render.Render(w, http.StatusOK, "checkin", view)
}

// checkinLogout ends the guest session this browser holds for the key's
// page: the guest cookie is cleared and the guest lands back on the
// credential form. That is the shared-phone-at-the-door case — the next
// person to scan the poster QR checks in as themselves, not as whoever
// used the phone before them. The key is resolved first so an unknown one
// stays a plain 404, like every other check-in route.
func (h *Handler) checkinLogout(w http.ResponseWriter, r *http.Request) {
	_, ok := h.gatheringByKey(w, r)
	if !ok {
		return
	}
	if err := h.sessions.GuestSignOut(w, r); err != nil {
		h.serverError(w, r, nil)
		return
	}
	http.Redirect(w, r, "/checkin/"+r.PathValue("key"), http.StatusSeeOther)
}
