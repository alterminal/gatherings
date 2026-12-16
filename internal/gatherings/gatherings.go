// Package gatherings serves the signed-in gathering management pages
// (listing, creating, editing and deleting the account's own gatherings),
// plus the anonymous guest self check-in page a check-in key opens.
package gatherings

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/session"
	"gatherings/internal/web"
)

// Field length limits mirroring the model's column sizes. Browsers get
// maxlength attributes as a hint; the server enforces the real limit in
// runes (PostgreSQL varchar counts characters, not bytes).
const (
	maxNameRunes  = 255
	maxDescRunes  = 1024
	maxLabelRunes = 255
)

// textColorPattern is the one shape the 大屏文字顏色 may take: a six-digit
// hex colour, as the browser's colour input submits it.
var textColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Handler serves the gathering management routes.
type Handler struct {
	db       *gorm.DB
	sessions *session.Store
	render   *web.Renderer

	// screenRefresh is how often an open live page — the screen (大屏) and
	// the draw control page — re-reads what it shows; NewHandler sets the
	// production interval and tests shorten it.
	screenRefresh time.Duration
}

// NewHandler wires the gathering routes' dependencies.
func NewHandler(db *gorm.DB, sessions *session.Store, render *web.Renderer) *Handler {
	return &Handler{
		db:            db,
		sessions:      sessions,
		render:        render,
		screenRefresh: defaultScreenRefresh,
	}
}

// Register mounts the routes on mux. The list lives at both / and
// /gatherings so the home page is the list itself. Table management
// nests under each gathering's own path.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", h.list)
	mux.HandleFunc("GET /gatherings", h.list)
	// The landing page is the anonymous front door: every signed-in route
	// sends visitors without a session here.
	mux.HandleFunc("GET /landing", h.landing)
	mux.HandleFunc("GET /gatherings/new", h.newForm)
	mux.HandleFunc("POST /gatherings", h.create)
	// Import creates a new gathering from an exported JSON file; it sits
	// beside /gatherings/new, before the {id} wildcard routes.
	mux.HandleFunc("GET /gatherings/import", h.importActivityForm)
	mux.HandleFunc("POST /gatherings/import", h.importActivity)
	mux.HandleFunc("GET /gatherings/{id}/edit", h.editForm)
	mux.HandleFunc("GET /gatherings/{id}/export", h.exportActivity)
	mux.HandleFunc("POST /gatherings/{id}", h.update)
	mux.HandleFunc("POST /gatherings/{id}/delete", h.delete)
	h.registerDashboardRoutes(mux)
	h.registerImageRoutes(mux)
	h.registerTableRoutes(mux)
	h.registerGuestRoutes(mux)
	h.registerGuestGroupRoutes(mux)
	h.registerSeatingRoutes(mux)
	h.registerGiftRoutes(mux)
	h.registerPrizeRoutes(mux)
	h.registerTestDataRoutes(mux)
	h.registerScreenRoutes(mux)
	h.registerDrawControlRoutes(mux)
	h.registerCheckinRoutes(mux)
	h.registerQRCodeRoutes(mux)
}

// requireAccount resolves the signed-in account or redirects to the
// landing page, the anonymous front door; the caller must stop when it
// returns nil.
func (h *Handler) requireAccount(w http.ResponseWriter, r *http.Request) *model.Account {
	id := h.sessions.AccountID(r)
	if id == uuid.Nil {
		http.Redirect(w, r, "/landing", http.StatusSeeOther)
		return nil
	}
	var acc model.Account
	if err := h.db.WithContext(r.Context()).First(&acc, "id = ?", id).Error; err != nil {
		// The account was deleted after the session was issued.
		_ = h.sessions.SignOut(w, r)
		http.Redirect(w, r, "/landing", http.StatusSeeOther)
		return nil
	}
	return &acc
}

// landing renders the public introduction page. Signed-in visitors are
// sent to their gathering list: the page's only action is signing in.
func (h *Handler) landing(w http.ResponseWriter, r *http.Request) {
	if h.sessions.AccountID(r) != uuid.Nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	h.render.Render(w, http.StatusOK, "landing", web.LandingView{Nav: web.Nav{Hidden: true}})
}

// nav builds the navigation bar state for the account.
func (h *Handler) nav(acc *model.Account) web.Nav {
	if acc == nil {
		return web.Nav{}
	}
	return web.Nav{SignedIn: true, Label: acc.Label()}
}

// navHome builds the sidebar state for pages outside any gathering, with
// the 我的活動 link highlighted.
func (h *Handler) navHome(acc *model.Account) web.Nav {
	n := h.nav(acc)
	n.Active = "home"
	return n
}

// navGathering builds the sidebar state for a page scoped to one
// gathering, adding the gathering's section links to the sidebar; active
// names the section link to highlight.
func (h *Handler) navGathering(acc *model.Account, g *model.Gathering, active string) web.Nav {
	n := h.nav(acc)
	if g != nil {
		n.GatheringID = g.ID
		n.GatheringName = g.Name
	}
	n.Active = active
	return n
}

// list renders the account's gatherings, newest first.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	var gs []model.Gathering
	err := h.db.WithContext(r.Context()).
		Where("owner_id = ?", acc.ID).
		Order("created_at DESC").
		Find(&gs).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "gatherings", web.GatheringsView{
		Nav:        h.navHome(acc),
		Gatherings: gs,
	})
}

// newForm renders the blank create form.
func (h *Handler) newForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	view := createView(web.GatheringForm{})
	view.Nav = h.navHome(acc)
	h.render.Render(w, http.StatusOK, "gathering_form", view)
}

// create stores a gathering submitted from the create form.
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	f, msg := parseForm(r)
	if msg != "" {
		h.renderFormError(w, r, acc, nil, createView(f.GatheringForm), msg)
		return
	}
	g := model.Gathering{
		OwnerID:              acc.ID,
		Name:                 f.Name,
		Description:          descPtr(f.Description),
		TimeZone:             f.TimeZone,
		TextColor:            f.TextColor,
		FireworksScale:       f.fireworksScale,
		FireworksSparks:      f.fireworksSparks,
		FireworksSparkScale:  f.fireworksSparkScale,
		ScreenQRCode:         f.ScreenQRCode,
		CheckinAccountLabel:  f.CheckinAccountLabel,
		CheckinPasswordLabel: f.CheckinPasswordLabel,
		StartsAt:             f.startsAt,
		EndsAt:               f.endsAt,
	}
	if err := h.db.WithContext(r.Context()).Create(&g).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, "/gatherings", http.StatusSeeOther)
}

// editForm renders the edit form pre-filled with the gathering.
func (h *Handler) editForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view := editView(formFromGathering(g), g.ID)
	view.Nav = h.navGathering(acc, g, "edit")
	h.render.Render(w, http.StatusOK, "gathering_form", view)
}

// update saves the edit form over an existing gathering.
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	f, msg := parseForm(r)
	if msg != "" {
		h.renderFormError(w, r, acc, g, editView(f.GatheringForm, g.ID), msg)
		return
	}
	g.Name = f.Name
	g.Description = descPtr(f.Description)
	g.TimeZone = f.TimeZone
	g.TextColor = f.TextColor
	g.FireworksScale = f.fireworksScale
	g.FireworksSparks = f.fireworksSparks
	g.FireworksSparkScale = f.fireworksSparkScale
	g.ScreenQRCode = f.ScreenQRCode
	g.CheckinAccountLabel = f.CheckinAccountLabel
	g.CheckinPasswordLabel = f.CheckinPasswordLabel
	g.StartsAt = f.startsAt
	g.EndsAt = f.endsAt
	if err := h.db.WithContext(r.Context()).Save(g).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	// The edit page's fetch posts here and takes the refreshed form as
	// JSON, so saving keeps the host on the page. A plain form post — the
	// no-JavaScript fallback — still lands on the list.
	if wantsJSON(r) {
		view := editView(formFromGathering(g), g.ID)
		h.renderGatheringForm(w, r, acc, view, true, http.StatusOK)
		return
	}
	http.Redirect(w, r, "/gatherings", http.StatusSeeOther)
}

// delete removes one of the account's gatherings.
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	// The image links go with the gathering (the cascade), but their
	// files do not: the rows are shared by nothing and unreachable
	// once the link is gone, so they are removed in the same
	// transaction rather than left as dead bytes.
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var imgs []model.GatheringImage
		if err := tx.Where("gathering_id = ?", g.ID).Find(&imgs).Error; err != nil {
			return err
		}
		for _, img := range imgs {
			if err := tx.Delete(&model.File{}, "id = ?", img.FileID).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&model.Gathering{}, g.ID).Error
	})
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, "/gatherings", http.StatusSeeOther)
}

// ownedGathering loads the gathering addressed by the route, provided it
// belongs to the account. A missing or foreign ID is an plain 404 so the
// response does not reveal whether the gathering exists.
func (h *Handler) ownedGathering(w http.ResponseWriter, r *http.Request, acc *model.Account) (*model.Gathering, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var g model.Gathering
	err = h.db.WithContext(r.Context()).First(&g, "id = ? AND owner_id = ?", id, acc.ID).Error
	switch {
	case err == nil:
		return &g, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
}

// form is one parsed gathering submission. Invalid submissions keep their
// raw field strings so the form can be re-rendered with the user's input.
type form struct {
	web.GatheringForm
	startsAt            *time.Time
	endsAt              *time.Time
	fireworksScale      float64
	fireworksSparks     int
	fireworksSparkScale float64
}

// parseForm reads and validates the create/edit form. It returns the
// form (always, for re-rendering) and a user-facing error message, empty
// when the submission is valid.
func parseForm(r *http.Request) (form, string) {
	var f form
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.Description = strings.TrimSpace(r.FormValue("description"))
	f.CheckinAccountLabel = strings.TrimSpace(r.FormValue("checkin_account_label"))
	f.CheckinPasswordLabel = strings.TrimSpace(r.FormValue("checkin_password_label"))
	f.StartsAt = strings.TrimSpace(r.FormValue("starts_at"))
	f.EndsAt = strings.TrimSpace(r.FormValue("ends_at"))
	f.TimeZone = strings.TrimSpace(r.FormValue("time_zone"))
	// The 中獎煙花大小 stays raw until validation so a bad value can be
	// echoed back into the form; blank means the default size.
	f.FireworksScale = strings.TrimSpace(r.FormValue("fireworks_scale"))
	f.FireworksSparks = strings.TrimSpace(r.FormValue("fireworks_sparks"))
	f.FireworksSparkScale = strings.TrimSpace(r.FormValue("fireworks_spark_scale"))
	// The colour picker always submits a value; only a ticked
	// 使用自訂顏色 keeps it, so an unticked box clears the colour and the
	// screen falls back to its default palette.
	if r.FormValue("use_text_color") != "" {
		f.TextColor = strings.ToLower(strings.TrimSpace(r.FormValue("text_color")))
	}
	// A ticked 大屏簽到 QR 碼 shows the check-in QR on the projector; an
	// unticked box switches it off again.
	f.ScreenQRCode = r.FormValue("screen_qr_code") != ""

	if f.Name == "" {
		return f, "請輸入活動名稱。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "活動名稱不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.Description) > maxDescRunes {
		return f, "描述不得超過 1024 字。"
	}
	if utf8.RuneCountInString(f.CheckinAccountLabel) > maxLabelRunes {
		return f, "簽到帳號標籤不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.CheckinPasswordLabel) > maxLabelRunes {
		return f, "簽到密碼標籤不得超過 255 字。"
	}
	if f.TextColor != "" && !textColorPattern.MatchString(f.TextColor) {
		return f, "文字顏色格式不正確，請使用 #rrggbb。"
	}
	if f.FireworksScale == "" {
		f.fireworksScale = model.DefaultFireworksScale
	} else {
		scale, err := strconv.ParseFloat(f.FireworksScale, 64)
		if err != nil || scale < model.MinFireworksScale || scale > model.MaxFireworksScale {
			return f, "煙花大小必須是 0.5 到 2 之間的數字。"
		}
		f.fireworksScale = scale
	}
	if f.FireworksSparks == "" {
		f.fireworksSparks = model.DefaultFireworksSparks
	} else {
		sparks, err := strconv.Atoi(f.FireworksSparks)
		if err != nil || sparks < model.MinFireworksSparks || sparks > model.MaxFireworksSparks {
			return f, "火花數必須是 12 到 200 的整數。"
		}
		f.fireworksSparks = sparks
	}
	if f.FireworksSparkScale == "" {
		f.fireworksSparkScale = model.DefaultFireworksSparkScale
	} else {
		sparkScale, err := strconv.ParseFloat(f.FireworksSparkScale, 64)
		if err != nil || sparkScale < model.MinFireworksSparkScale || sparkScale > model.MaxFireworksSparkScale {
			return f, "火花大小必須是 0.5 到 3 之間的數字。"
		}
		f.fireworksSparkScale = sparkScale
	}

	// The schedule's values are wall-clock times in the gathering's own
	// timezone, which defaults to the server's local zone when unset.
	loc := time.Local
	if f.TimeZone != "" {
		zone, err := time.LoadLocation(f.TimeZone)
		if err != nil {
			return f, "時區代碼不正確，請使用 IANA 時區名稱，例如 Asia/Taipei。"
		}
		// Store the zone's canonical name so the export and the edit form
		// read back what the schedule was interpreted in.
		f.TimeZone = zone.String()
		loc = zone
	}

	var err error
	if f.StartsAt != "" {
		f.startsAt, err = parseDatetimeLocal(f.StartsAt, loc)
		if err != nil {
			return f, "開始時間格式不正確。"
		}
	}
	if f.EndsAt != "" {
		f.endsAt, err = parseDatetimeLocal(f.EndsAt, loc)
		if err != nil {
			return f, "結束時間格式不正確。"
		}
	}
	if f.startsAt != nil && f.endsAt != nil && !f.endsAt.After(*f.startsAt) {
		return f, "結束時間必須晚於開始時間。"
	}
	return f, ""
}

// parseDatetimeLocal accepts the browser's datetime-local value with or
// without seconds and interprets it in the given timezone, the server's
// local zone for a gathering that never chose one.
func parseDatetimeLocal(s string, loc *time.Location) (*time.Time, error) {
	for _, layout := range []string{web.DatetimeLocalLayout, web.DatetimeLocalLayout + ":05"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return &t, nil
		}
	}
	return nil, errors.New("not a datetime-local value: " + s)
}

// createView builds the view for the create form.
func createView(f web.GatheringForm) web.GatheringFormView {
	return web.GatheringFormView{
		Form:        f,
		Action:      "/gatherings",
		Title:       "建立活動",
		SubmitLabel: "建立活動",
	}
}

// editView builds the view for the edit form of one gathering.
func editView(f web.GatheringForm, id uuid.UUID) web.GatheringFormView {
	action := "/gatherings/" + id.String()
	return web.GatheringFormView{
		Form:         f,
		Action:       action,
		Title:        "編輯活動",
		SubmitLabel:  "儲存變更",
		Stay:         true,
		DeleteAction: action + "/delete",
		ExportAction: action + "/export",
	}
}

// formFromGathering prefills the edit form's raw field values.
func formFromGathering(g *model.Gathering) web.GatheringForm {
	var desc string
	if g.Description != nil {
		desc = *g.Description
	}
	return web.GatheringForm{
		Name:                 g.Name,
		Description:          desc,
		TimeZone:             g.TimeZone,
		TextColor:            g.TextColor,
		FireworksScale:       strconv.FormatFloat(g.FireworksMultiplier(), 'f', -1, 64),
		FireworksSparks:      strconv.Itoa(g.FireworksSparkCount()),
		FireworksSparkScale:  strconv.FormatFloat(g.FireworksSparkMultiplier(), 'f', -1, 64),
		ScreenQRCode:         g.ScreenQRCode,
		CheckinAccountLabel:  g.CheckinAccountLabel,
		CheckinPasswordLabel: g.CheckinPasswordLabel,
		StartsAt:             web.FormatDatetimeLocalIn(g.StartsAt, g.TimeZone),
		EndsAt:               web.FormatDatetimeLocalIn(g.EndsAt, g.TimeZone),
	}
}

// renderFormError re-renders the form with a validation message. g is the
// gathering being edited, nil when a create submission failed validation.
func (h *Handler) renderFormError(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, view web.GatheringFormView, msg string) {
	if g != nil {
		view.Nav = h.navGathering(acc, g, "edit")
	} else {
		view.Nav = h.navHome(acc)
	}
	view.Error = msg
	// The edit page's fetch takes the form body back as JSON so a refused
	// save shows the message in place, with the host's own input still in
	// the fields, instead of a full page render.
	if g != nil && wantsJSON(r) {
		h.renderGatheringForm(w, r, acc, view, false, http.StatusUnprocessableEntity)
		return
	}
	h.render.Render(w, http.StatusUnprocessableEntity, "gathering_form", view)
}

// renderGatheringForm answers the edit page's fetch with the form's body as
// JSON, which the page swaps in place. saved marks a successful save, whose
// answer also carries the stored name so the sidebar and the tab title
// follow a rename without a reload. The fragment arrives escaped from
// html/template, so it is safe to inject.
func (h *Handler) renderGatheringForm(w http.ResponseWriter, r *http.Request, acc *model.Account, view web.GatheringFormView, saved bool, status int) {
	view.Saved = saved
	html, err := h.render.Fragment("gathering_form", "gathering-form-body", view)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	name := ""
	if saved {
		name = view.Form.Name
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		HTML  string `json:"html"`
		Name  string `json:"name"`
		Title string `json:"title"`
	}{HTML: html, Name: name, Title: view.Title})
}

// serverError renders the generic error page.
func (h *Handler) serverError(w http.ResponseWriter, r *http.Request, acc *model.Account) {
	h.render.Render(w, http.StatusInternalServerError, "error", web.ErrorView{Nav: h.nav(acc)})
}

// wantsJSON reports whether the request came from one of the pages' fetch
// calls, which take the refreshed page body as JSON instead of a
// redirect. A plain form post — the no-JavaScript fallback — keeps
// redirecting.
func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

// descPtr maps an empty description back to a NULL column.
func descPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
