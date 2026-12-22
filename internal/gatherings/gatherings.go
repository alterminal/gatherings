// Package gatherings serves the signed-in gathering management pages
// (listing, creating, editing and deleting the account's own gatherings),
// plus the anonymous guest self check-in page a check-in key opens.
package gatherings

import (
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

// Register mounts the routes on mux. The list, landing, create/edit form
// and dashboard pages were the first moved to the React front end: their
// GET routes serve the SPA shell, which talks to the JSON API under /api.
// The remaining pages are still rendered from HTML templates here.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", h.spaPage)
	mux.HandleFunc("GET /gatherings", h.spaPage)
	// The landing page is the anonymous front door: every signed-in route
	// sends visitors without a session here.
	mux.HandleFunc("GET /landing", h.spaPage)
	mux.HandleFunc("GET /gatherings/new", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/edit", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/dashboard", h.spaPage)
	// Image and table management moved to the React front end; their GET
	// page routes serve the SPA shell and talk to the /api routes below.
	mux.HandleFunc("GET /gatherings/{id}/images", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/tables", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/tables/new", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/tables/batch", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/tables/{tid}/edit", h.spaPage)
	// 賓客管理（列表、新增、編輯與匯入）也搬到 React 前端；頁面路由送 SPA
	// 殼層，資料改走 /api/gatherings/{id}/guests 系列路由。範本下載仍是
	// 一般檔案回應（registerGuestRoutes）。
	mux.HandleFunc("GET /gatherings/{id}/guests", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/guests/new", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/guests/import", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/guests/{guestID}/edit", h.spaPage)
	// 群組管理、座位安排與禮物登記也搬到 React 前端；頁面路由送 SPA 殼層，
	// 資料改走 /api/gatherings/{id}/groups、/seating、/gifts 系列路由。
	mux.HandleFunc("GET /gatherings/{id}/groups", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/groups/new", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/groups/{groupID}/edit", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/groups/{groupID}/members", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/seating", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/gifts", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/gifts/new", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/gifts/{giftID}/edit", h.spaPage)
	// 獎品管理（列表、新增、編輯與匯入）與測試數據也搬到 React 前端；頁面
	// 路由送 SPA 殼層，資料改走 /api/gatherings/{id}/prizes 系列路由。匯入
	// 範本下載與抽獎控制頁的表單端點仍是 Go 的一般回應（registerPrizeRoutes）。
	mux.HandleFunc("GET /gatherings/{id}/prizes", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/prizes/new", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/prizes/import", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/prizes/{prizeID}/edit", h.spaPage)
	mux.HandleFunc("GET /gatherings/{id}/testdata", h.spaPage)
	h.registerAPIRoutes(mux)
	h.registerGuestAPIRoutes(mux)
	h.registerPrizeAPIRoutes(mux)
	// Import creates a new gathering from an exported JSON file; it sits
	// beside /gatherings/new, before the {id} wildcard routes.
	mux.HandleFunc("GET /gatherings/import", h.importActivityForm)
	mux.HandleFunc("POST /gatherings/import", h.importActivity)
	mux.HandleFunc("GET /gatherings/{id}/export", h.exportActivity)
	h.registerImageRoutes(mux)
	h.registerGuestRoutes(mux)
	h.registerGuestGroupRoutes(mux)
	h.registerSeatingRoutes(mux)
	h.registerGiftRoutes(mux)
	h.registerPrizeRoutes(mux)
	h.registerScreenRoutes(mux)
	h.registerDrawControlRoutes(mux)
	h.registerCheckinRoutes(mux)
	h.registerQRCodeRoutes(mux)
}

// spaPage serves the React app shell for a route the front end owns.
func (h *Handler) spaPage(w http.ResponseWriter, r *http.Request) {
	web.ServeSPAIndex(w, r)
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

// form is one parsed gathering submission.
type form struct {
	Name                 string
	Description          string
	CheckinAccountLabel  string
	CheckinPasswordLabel string
	StartsAt             string
	EndsAt               string
	TimeZone             string
	TextColor            string
	FireworksScale       string
	FireworksSparks      string
	FireworksSparkScale  string
	ScreenQRCode         bool
	startsAt             *time.Time
	endsAt               *time.Time
	fireworksScale       float64
	fireworksSparks      int
	fireworksSparkScale  float64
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
