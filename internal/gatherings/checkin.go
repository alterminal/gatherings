package gatherings

// This file serves the guest-facing self check-in page that a gathering's
// check-in key opens (/checkin/{key}): the event's information, plus the
// account and password each guest received from the host, which together
// check exactly one guest of that gathering in. It is the one page outside
// the signed-in area — guests are entries on an invite list, not
// application accounts.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// Messages for the check-in page's failed submissions.
const (
	checkinBlankMsg    = "請輸入簽到帳號與密碼。"
	checkinBadCredsMsg = "帳號或密碼不正確，請確認後再試一次。"
)

// registerCheckinRoutes mounts the guest self check-in routes on mux. They
// live at the top level rather than under /gatherings because a check-in
// key is globally unique and resolves to one gathering by itself — the
// poster's QR code carries only the key, no gathering ID.
func (h *Handler) registerCheckinRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /checkin/{key}", h.checkinForm)
	mux.HandleFunc("POST /checkin/{key}", h.checkinSubmit)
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

// checkinForm renders the check-in page for one key: the gathering's
// information so the guest can confirm they are at the right event, and
// the account and password form. The key names the event, not any
// individual — the page shows nothing about the guest list until the
// credentials check out.
func (h *Handler) checkinForm(w http.ResponseWriter, r *http.Request) {
	g, ok := h.gatheringByKey(w, r)
	if !ok {
		return
	}
	h.render.Render(w, http.StatusOK, "checkin", web.CheckinView{
		Nav:       web.Nav{Hidden: true},
		Key:       r.PathValue("key"),
		Gathering: *g,
	})
}

// checkinSubmit checks a guest in with the account and password from the
// form. The key opened the event's door; the credentials say who walked
// through it — within the gathering they name exactly one guest, so every
// guest scans the same poster QR and types their own pair. A guest who is
// already checked in keeps their original time, matching the
// host-operated toggle on the guest list.
func (h *Handler) checkinSubmit(w http.ResponseWriter, r *http.Request) {
	g, ok := h.gatheringByKey(w, r)
	if !ok {
		return
	}
	view := web.CheckinView{Nav: web.Nav{Hidden: true}, Key: r.PathValue("key"), Gathering: *g}
	view.Account = strings.TrimSpace(r.FormValue("account"))
	password := strings.TrimSpace(r.FormValue("password"))
	if view.Account == "" || password == "" {
		view.Error = checkinBlankMsg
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
		view.AlreadyCheckedIn = guest.CheckinAt != nil
		if !view.AlreadyCheckedIn {
			now := time.Now()
			if err := h.db.WithContext(r.Context()).
				Model(&guest).Update("checkin_at", now).Error; err != nil {
				h.serverError(w, r, nil)
				return
			}
			guest.CheckinAt = &now
		}
		view.Guest = &guest
		h.render.Render(w, http.StatusOK, "checkin", view)
	}
}
