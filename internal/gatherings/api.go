package gatherings

// JSON API for the React front end (/api/...). The front end was split out
// of the server-rendered pages; these handlers return the same data the Go
// templates used to render, reusing the same parsing, validation and
// database code. Errors carry a user-facing Traditional Chinese message in
// {"error": "..."}.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// registerAPIRoutes mounts the JSON API the React pages call.
func (h *Handler) registerAPIRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/session", h.apiSession)
	mux.HandleFunc("GET /api/gatherings", h.apiListGatherings)
	mux.HandleFunc("POST /api/gatherings", h.apiCreateGathering)
	mux.HandleFunc("GET /api/gatherings/{id}", h.apiGetGathering)
	mux.HandleFunc("PUT /api/gatherings/{id}", h.apiUpdateGathering)
	mux.HandleFunc("DELETE /api/gatherings/{id}", h.apiDeleteGathering)
	mux.HandleFunc("GET /api/gatherings/{id}/dashboard", h.apiDashboard)
	mux.HandleFunc("POST /api/gatherings/{id}/status", h.apiUpdateStatus)
	h.registerManageAPIRoutes(mux)
}

type apiSessionResponse struct {
	SignedIn bool   `json:"signedIn"`
	Label    string `json:"label"`
}

type apiGatheringSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	TimeZone    string `json:"timeZone"`
	// Schedule is the list's preformatted schedule line in the gathering's
	// own zone, e.g. "2026-12-24 18:00～2026-12-24 21:30（Asia/Taipei）"
	// or 時間未定.
	Schedule string `json:"schedule"`
}

type apiGatheringsResponse struct {
	Gatherings []apiGatheringSummary `json:"gatherings"`
}

// apiGatheringDetail carries the edit form's field values as strings, the
// same shapes the form submits, so a round trip does not lose precision or
// reformat what the host typed.
type apiGatheringDetail struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Description          string `json:"description"`
	StartsAt             string `json:"startsAt"`
	EndsAt               string `json:"endsAt"`
	TimeZone             string `json:"timeZone"`
	TextColor            string `json:"textColor"`
	FireworksScale       string `json:"fireworksScale"`
	FireworksSparks      string `json:"fireworksSparks"`
	FireworksSparkScale  string `json:"fireworksSparkScale"`
	ScreenQRCode         bool   `json:"screenQRCode"`
	CheckinAccountLabel  string `json:"checkinAccountLabel"`
	CheckinPasswordLabel string `json:"checkinPasswordLabel"`
}

type apiDashboardGathering struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	StatusLabel string `json:"statusLabel"`
	TimeZone    string `json:"timeZone"`
}

type apiCheckin struct {
	Name string `json:"name"`
	Time string `json:"time"`
}

type apiDashboardResponse struct {
	Gathering      apiDashboardGathering `json:"gathering"`
	UpdatedAt      string                `json:"updatedAt"`
	GuestTotal     int64                 `json:"guestTotal"`
	CheckedIn      int64                 `json:"checkedIn"`
	NotCheckedIn   int64                 `json:"notCheckedIn"`
	CheckinPercent int64                 `json:"checkinPercent"`
	PersonTotal    int64                 `json:"personTotal"`
	Seated         int64                 `json:"seated"`
	Unseated       int64                 `json:"unseated"`
	TableCount     int64                 `json:"tableCount"`
	TotalSeats     int64                 `json:"totalSeats"`
	OverfullTables int64                 `json:"overfullTables"`
	GiftCount      int64                 `json:"giftCount"`
	CashGiftCount  int64                 `json:"cashGiftCount"`
	GiftTotal      int64                 `json:"giftTotal"`
	PrizeCount     int64                 `json:"prizeCount"`
	PrizeQuantity  int64                 `json:"prizeQuantity"`
	WinnerCount    int64                 `json:"winnerCount"`
	RecentCheckins []apiCheckin          `json:"recentCheckins"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// apiAccount resolves the signed-in account for an API request, answering
// 401 JSON when there is none (the SPA then sends the visitor to /landing).
func (h *Handler) apiAccount(w http.ResponseWriter, r *http.Request) *model.Account {
	id := h.sessions.AccountID(r)
	if id == uuid.Nil {
		writeAPIError(w, http.StatusUnauthorized, "請先登入。")
		return nil
	}
	var acc model.Account
	if err := h.db.WithContext(r.Context()).First(&acc, "id = ?", id).Error; err != nil {
		// The account was deleted after the session was issued.
		_ = h.sessions.SignOut(w, r)
		writeAPIError(w, http.StatusUnauthorized, "請先登入。")
		return nil
	}
	return &acc
}

// apiOwnedGathering loads the gathering addressed by the route, provided it
// belongs to the account, answering 404 JSON otherwise.
func (h *Handler) apiOwnedGathering(w http.ResponseWriter, r *http.Request, acc *model.Account) *model.Gathering {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到活動。")
		return nil
	}
	var g model.Gathering
	err = h.db.WithContext(r.Context()).First(&g, "id = ? AND owner_id = ?", id, acc.ID).Error
	switch {
	case err == nil:
		return &g
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到活動。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil
}

// apiSession tells the SPA whether the visitor is signed in and, if so,
// whose label to show in the sidebar. Anonymous visitors are not an error.
func (h *Handler) apiSession(w http.ResponseWriter, r *http.Request) {
	id := h.sessions.AccountID(r)
	if id == uuid.Nil {
		writeJSON(w, http.StatusOK, apiSessionResponse{})
		return
	}
	var acc model.Account
	if err := h.db.WithContext(r.Context()).First(&acc, "id = ?", id).Error; err != nil {
		_ = h.sessions.SignOut(w, r)
		writeJSON(w, http.StatusOK, apiSessionResponse{})
		return
	}
	writeJSON(w, http.StatusOK, apiSessionResponse{SignedIn: true, Label: acc.Label()})
}

// apiListGatherings returns the account's gatherings, newest first.
func (h *Handler) apiListGatherings(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	var gs []model.Gathering
	err := h.db.WithContext(r.Context()).
		Where("owner_id = ?", acc.ID).
		Order("created_at DESC").
		Find(&gs).Error
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	out := make([]apiGatheringSummary, 0, len(gs))
	for i := range gs {
		g := &gs[i]
		desc := ""
		if g.Description != nil {
			desc = *g.Description
		}
		out = append(out, apiGatheringSummary{
			ID:          g.ID.String(),
			Name:        g.Name,
			Description: desc,
			TimeZone:    g.TimeZone,
			Schedule:    scheduleText(g),
		})
	}
	writeJSON(w, http.StatusOK, apiGatheringsResponse{Gatherings: out})
}

// scheduleText formats one gathering's schedule line the way the list used
// to render it: both ends in the gathering's zone, （未定） for a missing
// end, the zone name in parentheses when one was chosen.
func scheduleText(g *model.Gathering) string {
	if g.StartsAt == nil && g.EndsAt == nil {
		return "時間未定"
	}
	start, end := "（未定）", "（未定）"
	if g.StartsAt != nil {
		start = formatScheduleTime(g.StartsAt, g.TimeZone)
	}
	if g.EndsAt != nil {
		end = formatScheduleTime(g.EndsAt, g.TimeZone)
	}
	text := start + "～" + end
	if g.TimeZone != "" {
		text += "（" + g.TimeZone + "）"
	}
	return text
}

func formatScheduleTime(t *time.Time, zone string) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.In(model.LocationOf(zone)).Format("2006-01-02 15:04")
}

// apiDetail describes one gathering in the edit form's field shapes.
func apiDetail(g *model.Gathering) apiGatheringDetail {
	desc := ""
	if g.Description != nil {
		desc = *g.Description
	}
	return apiGatheringDetail{
		ID:                   g.ID.String(),
		Name:                 g.Name,
		Description:          desc,
		StartsAt:             web.FormatDatetimeLocalIn(g.StartsAt, g.TimeZone),
		EndsAt:               web.FormatDatetimeLocalIn(g.EndsAt, g.TimeZone),
		TimeZone:             g.TimeZone,
		TextColor:            g.TextColor,
		FireworksScale:       strconv.FormatFloat(g.FireworksMultiplier(), 'f', -1, 64),
		FireworksSparks:      strconv.Itoa(g.FireworksSparkCount()),
		FireworksSparkScale:  strconv.FormatFloat(g.FireworksSparkMultiplier(), 'f', -1, 64),
		ScreenQRCode:         g.ScreenQRCode,
		CheckinAccountLabel:  g.CheckinAccountLabel,
		CheckinPasswordLabel: g.CheckinPasswordLabel,
	}
}

// apiGetGathering returns one owned gathering for the edit form.
func (h *Handler) apiGetGathering(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	writeJSON(w, http.StatusOK, apiDetail(g))
}

// apiCreateGathering stores a gathering from the create form. Field names
// and validation are the same as the server-rendered form's.
func (h *Handler) apiCreateGathering(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	f, msg := parseForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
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
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusCreated, apiDetail(&g))
}

// apiUpdateGathering saves the edit form over an existing gathering.
func (h *Handler) apiUpdateGathering(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	f, msg := parseForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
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
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, apiDetail(g))
}

// apiDeleteGathering removes one of the account's gatherings, deleting the
// image files it owned in the same transaction (the image links follow by
// cascade; their files do not).
func (h *Handler) apiDeleteGathering(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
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
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiDashboard returns the gathering's live statistics for the dashboard.
func (h *Handler) apiDashboard(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	stats, err := h.loadDashboard(r.Context(), g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	var percent int64
	if stats.Guests.GuestTotal > 0 {
		percent = stats.Guests.CheckedIn * 100 / stats.Guests.GuestTotal
	}
	recent := make([]apiCheckin, 0, len(stats.RecentCheckins))
	for i := range stats.RecentCheckins {
		guest := &stats.RecentCheckins[i]
		recent = append(recent, apiCheckin{
			Name: guest.Name,
			Time: web.CheckinTimeIn(guest.CheckinAt, g.TimeZone),
		})
	}
	writeJSON(w, http.StatusOK, apiDashboardResponse{
		Gathering: apiDashboardGathering{
			ID:          g.ID.String(),
			Name:        g.Name,
			Status:      string(g.Status),
			StatusLabel: g.Status.Label(),
			TimeZone:    g.TimeZone,
		},
		UpdatedAt:      stats.UpdatedAt.Format("15:04:05"),
		GuestTotal:     stats.Guests.GuestTotal,
		CheckedIn:      stats.Guests.CheckedIn,
		NotCheckedIn:   stats.Guests.GuestTotal - stats.Guests.CheckedIn,
		CheckinPercent: percent,
		PersonTotal:    stats.Guests.PersonTotal,
		Seated:         stats.Guests.Seated,
		Unseated:       stats.Guests.PersonTotal - stats.Guests.Seated,
		TableCount:     stats.Tables.TableCount,
		TotalSeats:     stats.Tables.TotalSeats,
		OverfullTables: stats.OverfullTables,
		GiftCount:      stats.Gifts.GiftCount,
		CashGiftCount:  stats.Gifts.CashGiftCount,
		GiftTotal:      stats.Gifts.GiftTotal,
		PrizeCount:     stats.Prizes.PrizeCount,
		PrizeQuantity:  stats.Prizes.PrizeQuantity,
		WinnerCount:    stats.Prizes.WinnerCount,
		RecentCheckins: recent,
	})
}

// dashboardPath is the dashboard page (a route the React front end owns)
// of one gathering; the activity import redirects there after creating one.
func dashboardPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/dashboard"
}

// apiUpdateStatus switches the gathering's lifecycle status from the
// dashboard's status controls. An unknown status gets the same plain 404
// as the other select-driven routes.
func (h *Handler) apiUpdateStatus(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	status := model.GatheringStatus(r.FormValue("status"))
	switch status {
	case model.GatheringNotStarted, model.GatheringStarted, model.GatheringDrawing, model.GatheringEnded:
	default:
		writeAPIError(w, http.StatusNotFound, "找不到活動。")
		return
	}
	if g.Status != status {
		if err := h.db.WithContext(r.Context()).Model(g).Update("status", status).Error; err != nil {
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": string(status)})
}
