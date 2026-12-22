package gatherings

// JSON API for the prize management pages (獎品管理) migrated to the React
// front end: the tier list with each tier's winners, quota stats and
// 限定群組, the create/edit form fields, the status switch (等待／等待抽獎／
// 正在抽獎／已抽完), the list's 抽出一位 draw, the winner cancel (重抽) and the
// Excel import. Field names and validation are the same as the old HTML
// forms'; the handlers reuse the same parsing, writePrize and draw code.

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/model"
)

// registerPrizeAPIRoutes mounts the prize JSON routes. The literal
// "import" segment outranks the {prizeID} wildcard, so the import takes
// precedence for it.
func (h *Handler) registerPrizeAPIRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gatherings/{id}/prizes", h.apiListPrizes)
	mux.HandleFunc("POST /api/gatherings/{id}/prizes", h.apiCreatePrize)
	mux.HandleFunc("POST /api/gatherings/{id}/prizes/import", h.apiImportPrizes)
	mux.HandleFunc("GET /api/gatherings/{id}/prizes/{prizeID}", h.apiGetPrize)
	mux.HandleFunc("PUT /api/gatherings/{id}/prizes/{prizeID}", h.apiUpdatePrize)
	mux.HandleFunc("DELETE /api/gatherings/{id}/prizes/{prizeID}", h.apiDeletePrize)
	mux.HandleFunc("POST /api/gatherings/{id}/prizes/{prizeID}/status", h.apiUpdatePrizeStatus)
	mux.HandleFunc("POST /api/gatherings/{id}/prizes/{prizeID}/draw", h.apiDrawWinner)
	mux.HandleFunc("DELETE /api/gatherings/{id}/prizes/{prizeID}/winners/{winnerID}", h.apiDeleteWinner)
}

// apiPrizeWinner is one drawn name under its tier, in draw order. The
// account travels beside the name so two guests who share a name can be
// told apart, as on the old list.
type apiPrizeWinner struct {
	ID           string `json:"id"`
	GuestName    string `json:"guestName"`
	GuestAccount string `json:"guestAccount"`
}

// apiPrize is one tier the list shows and the edit form reads: the quota
// stats (drawnCount against quantity), both labels for the select-driven
// fields and the 限定群組 (blank groupId means everyone may win).
type apiPrize struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Quantity        int              `json:"quantity"`
	Position        int              `json:"position"`
	Status          string           `json:"status"`
	StatusLabel     string           `json:"statusLabel"`
	DrawMethod      string           `json:"drawMethod"`
	DrawMethodLabel string           `json:"drawMethodLabel"`
	GroupID         string           `json:"groupId"`
	GroupName       string           `json:"groupName"`
	DrawnCount      int              `json:"drawnCount"`
	Winners         []apiPrizeWinner `json:"winners"`
}

type apiPrizesResponse struct {
	Gathering     apiPageGathering `json:"gathering"`
	Prizes        []apiPrize       `json:"prizes"`
	TotalQuantity int              `json:"totalQuantity"`
}

// prizePayload converts one stored tier, given its winners in draw order
// and its 限定群組 name ("" when the tier has none).
func prizePayload(prize *model.Prize, winners []model.Winner, groupName string) apiPrize {
	out := apiPrize{
		ID:              prize.ID.String(),
		Name:            prize.Name,
		Quantity:        prize.Quantity,
		Position:        prize.Position,
		Status:          string(prize.Status),
		StatusLabel:     prize.Status.Label(),
		DrawMethod:      string(prize.DrawMethod),
		DrawMethodLabel: prize.DrawMethod.Label(),
		GroupName:       groupName,
		Winners:         make([]apiPrizeWinner, 0, len(winners)),
	}
	if prize.GroupID != nil {
		out.GroupID = prize.GroupID.String()
	}
	for _, winner := range winners {
		out.Winners = append(out.Winners, apiPrizeWinner{
			ID:           winner.ID.String(),
			GuestName:    winner.GuestName,
			GuestAccount: winner.GuestAccount,
		})
	}
	out.DrawnCount = len(out.Winners)
	return out
}

// loadPrizes reads the gathering's tiers in draw order with their winner
// records, 限定群組 names and the quota total — the same body the old list
// page rendered.
func (h *Handler) loadPrizes(r *http.Request, g *model.Gathering) (apiPrizesResponse, error) {
	resp := apiPrizesResponse{Gathering: pageGathering(g), Prizes: []apiPrize{}}
	var prizes []model.Prize
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("position ASC, created_at ASC").
		Find(&prizes).Error
	if err != nil {
		return resp, err
	}
	var winnerRows []model.Winner
	err = h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC, id ASC").
		Find(&winnerRows).Error
	if err != nil {
		return resp, err
	}
	winners := make(map[uuid.UUID][]model.Winner)
	var groupIDs []uuid.UUID
	for _, winner := range winnerRows {
		winners[winner.PrizeID] = append(winners[winner.PrizeID], winner)
	}
	for _, prize := range prizes {
		if prize.GroupID != nil {
			groupIDs = append(groupIDs, *prize.GroupID)
		}
	}
	groupNames, err := guestGroupNames(h.db.WithContext(r.Context()), g.ID, groupIDs)
	if err != nil {
		return resp, err
	}
	for i := range prizes {
		prize := &prizes[i]
		groupName := ""
		if prize.GroupID != nil {
			groupName = groupNames[*prize.GroupID]
		}
		resp.Prizes = append(resp.Prizes, prizePayload(prize, winners[prize.ID], groupName))
		resp.TotalQuantity += prize.Quantity
	}
	return resp, nil
}

// apiPrizesList answers an action of the list (status switch, draw, winner
// cancel) with the refreshed body, so the page swaps in the new state
// without a second request.
func (h *Handler) apiPrizesList(w http.ResponseWriter, r *http.Request, g *model.Gathering) {
	resp, err := h.loadPrizes(r, g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) apiListPrizes(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	h.apiPrizesList(w, r, g)
}

// apiGetPrize returns one tier for the edit form. The winners travel
// along; the form reads only the field values.
func (h *Handler) apiGetPrize(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	prize, ok := h.apiOwnedPrize(w, r, g)
	if !ok {
		return
	}
	var winners []model.Winner
	err := h.db.WithContext(r.Context()).
		Where("prize_id = ?", prize.ID).
		Order("created_at ASC, id ASC").
		Find(&winners).Error
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	groupName := ""
	if prize.GroupID != nil {
		names, err := guestGroupNames(h.db.WithContext(r.Context()), g.ID, []uuid.UUID{*prize.GroupID})
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
		groupName = names[*prize.GroupID]
	}
	writeJSON(w, http.StatusOK, prizePayload(prize, winners, groupName))
}

// apiCreatePrize stores a tier from the create form. A blank position
// appends the tier after the gathering's current last one; the test-data
// page's random generator posts here too, one tier per call.
func (h *Handler) apiCreatePrize(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	f, msg := parsePrizeForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	position := f.position
	if position == nil {
		var maxPos int
		err := h.db.WithContext(r.Context()).Model(&model.Prize{}).
			Where("gathering_id = ?", g.ID).
			Select("COALESCE(MAX(position), 0)").
			Scan(&maxPos).Error
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
		next := maxPos + 1
		position = &next
	}
	prize := model.Prize{
		GatheringID: g.ID,
		Name:        f.Name,
		Quantity:    f.quantity,
		Position:    *position,
		DrawMethod:  f.drawMethod,
		GroupID:     f.groupID,
	}
	if err := h.writePrize(r.Context(), g.ID, &prize, true); err != nil {
		if errors.Is(err, errPrizeGroupMissing) {
			writeAPIError(w, http.StatusUnprocessableEntity, prizeGroupMissingMessage)
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusCreated, prizePayload(&prize, nil, ""))
}

// apiUpdatePrize saves the edit form over an existing tier. A blank
// position keeps the stored one.
func (h *Handler) apiUpdatePrize(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	prize, ok := h.apiOwnedPrize(w, r, g)
	if !ok {
		return
	}
	f, msg := parsePrizeForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	prize.Name = f.Name
	prize.Quantity = f.quantity
	prize.DrawMethod = f.drawMethod
	prize.GroupID = f.groupID
	if f.position != nil {
		prize.Position = *f.position
	}
	if err := h.writePrize(r.Context(), g.ID, prize, false); err != nil {
		if errors.Is(err, errPrizeGroupMissing) {
			writeAPIError(w, http.StatusUnprocessableEntity, prizeGroupMissingMessage)
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, prizePayload(prize, nil, ""))
}

// apiDeletePrize removes one of the gathering's tiers; its winner records
// follow by cascade.
func (h *Handler) apiDeletePrize(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	prize, ok := h.apiOwnedPrize(w, r, g)
	if !ok {
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.Prize{}, prize.ID).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiUpdatePrizeStatus switches one tier's draw status from the list's
// per-row controls. The posted value must be one of the model's statuses;
// anything else is tampering and gets a 404, like the gathering status
// route. Transitions are unrestricted so the host can correct a mistaken
// switch, with one rule: only one tier of a gathering is 正在抽獎 at a time,
// so putting a tier on stage takes the one already there off — see
// demoteDrawingPrizes. The answer is the refreshed list.
func (h *Handler) apiUpdatePrizeStatus(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	prize, ok := h.apiOwnedPrize(w, r, g)
	if !ok {
		return
	}
	status := model.PrizeStatus(r.FormValue("status"))
	switch status {
	case model.PrizePending, model.PrizeWaiting, model.PrizeDrawing, model.PrizeDrawn:
	default:
		writeAPIError(w, http.StatusNotFound, "找不到獎品。")
		return
	}
	if err := h.setPrizeStatus(r.Context(), g, prize, status); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	h.apiPrizesList(w, r, g)
}

// setPrizeStatus writes one tier's new status, taking any other tier of
// the gathering off stage when it goes on, and clearing the random-pick
// nonce: a tier switched by hand is the host's own pick, not a random one,
// so the screen must not play the 隨機下一份 reveal for it. A no-op switch
// (the tier already carries the status) writes nothing.
func (h *Handler) setPrizeStatus(ctx context.Context, g *model.Gathering, prize *model.Prize, status model.PrizeStatus) error {
	if prize.Status == status {
		return nil
	}
	return h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if status == model.PrizeDrawing {
			// Lock the gathering so two tiers switched on stage at
			// the same moment cannot both end up 正在抽獎.
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("id").Take(&model.Gathering{}, "id = ?", g.ID).Error; err != nil {
				return err
			}
			if err := demoteDrawingPrizes(tx, g.ID, prize.ID); err != nil {
				return err
			}
		}
		return tx.Model(prize).
			Updates(map[string]any{"status": status, "random_token": ""}).Error
	})
}

// apiDrawWinner draws one winner for a tier from the list's 抽出一位
// button. A refusal (tier not 正在抽獎, quota exhausted, empty pool) comes
// back as a 422 carrying the refusal's message; a successful draw answers
// with the refreshed list, the new winner under its tier.
func (h *Handler) apiDrawWinner(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	prize, ok := h.apiOwnedPrize(w, r, g)
	if !ok {
		return
	}
	// Only a tier the host has put on stage can be drawn: the screen must
	// be showing the roll before a winner may come out of it.
	if prize.Status != model.PrizeDrawing {
		writeAPIError(w, http.StatusUnprocessableEntity, drawNotStaged.Error())
		return
	}
	if err := h.drawOne(r.Context(), g, prize); err != nil {
		var refusal drawRefusal
		if errors.As(err, &refusal) {
			writeAPIError(w, http.StatusUnprocessableEntity, refusal.Error())
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	h.apiPrizesList(w, r, g)
}

// apiDeleteWinner cancels one winner record (重抽) from the list's ✕: the
// tier's quota counts the slot as open again and the guest returns to the
// pool for later draws. The answer is the refreshed list.
func (h *Handler) apiDeleteWinner(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	prize, ok := h.apiOwnedPrize(w, r, g)
	if !ok {
		return
	}
	winnerID, err := uuid.Parse(r.PathValue("winnerID"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到中獎紀錄。")
		return
	}
	// The record is scoped through its tier and gathering, so a foreign
	// winner ID names nothing here and the delete simply affects no row.
	err = h.db.WithContext(r.Context()).
		Delete(&model.Winner{}, "id = ? AND prize_id = ? AND gathering_id = ?", winnerID, prize.ID, g.ID).Error
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	h.apiPrizesList(w, r, g)
}

// apiOwnedPrize loads the tier addressed by the route, provided it belongs
// to the gathering, answering 404 JSON otherwise.
func (h *Handler) apiOwnedPrize(w http.ResponseWriter, r *http.Request, g *model.Gathering) (*model.Prize, bool) {
	id, err := uuid.Parse(r.PathValue("prizeID"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到獎品。")
		return nil, false
	}
	var prize model.Prize
	err = h.db.WithContext(r.Context()).First(&prize, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &prize, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到獎品。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil, false
}
