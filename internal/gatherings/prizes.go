package gatherings

// This file serves the prize (獎品) management pages nested under one of
// the account's gatherings: listing the lottery's prize tiers in draw
// order, creating, editing and deleting them, and switching each tier's
// draw status (等待／等待抽獎／正在抽獎／已抽完) by hand. The tiers define what a
// draw will hand out — see model.Prize; the draw screen shows the tier
// marked 正在抽獎 — only one at a time — while winner records will build
// on check-in later.
//
// The list drives those actions over the API rather than by submitting
// forms: a request sent with Accept: application/json is answered with
// the refreshed list body — the tiers, their winners and the quota total
// after the change — which the page swaps in place, so a switch, a
// delete or a draw never costs a full page load. A plain form post keeps
// the redirects as the no-JavaScript fallback.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

// maxQuantity is the upper bound on a prize's winner count (名額). It
// stays well below the int4 column range so a syntactically valid form
// can never overflow at the database and surface as a 500.
const maxQuantity = 9999

// prizeDrawMethods are the draw methods the prize form offers, in form
// order. The first is the default a blank submission falls back to.
var prizeDrawMethods = []model.PrizeDrawMethod{
	model.PrizeDrawNormal,
	model.PrizeDrawGroup,
}

// registerPrizeRoutes mounts the prize routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name the gathering routes
// already registered; the prize's own segment is {prizeID}.
func (h *Handler) registerPrizeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/prizes", h.listPrizes)
	mux.HandleFunc("GET /gatherings/{id}/prizes/state", h.prizesState)
	mux.HandleFunc("GET /gatherings/{id}/prizes/new", h.newPrizeForm)
	mux.HandleFunc("POST /gatherings/{id}/prizes", h.createPrize)
	// The literal "state" and "import" segments outrank the {prizeID}
	// wildcard of the update route, so these take precedence for them.
	mux.HandleFunc("GET /gatherings/{id}/prizes/import", h.importPrizesForm)
	mux.HandleFunc("POST /gatherings/{id}/prizes/import", h.importPrizes)
	mux.HandleFunc("GET /gatherings/{id}/prizes/import/template", h.prizesImportTemplate)
	mux.HandleFunc("GET /gatherings/{id}/prizes/{prizeID}/edit", h.editPrizeForm)
	mux.HandleFunc("POST /gatherings/{id}/prizes/{prizeID}", h.updatePrize)
	mux.HandleFunc("POST /gatherings/{id}/prizes/{prizeID}/delete", h.deletePrize)
	mux.HandleFunc("POST /gatherings/{id}/prizes/{prizeID}/status", h.updatePrizeStatus)
	// Drawing a tier's next winner and cancelling a winner record (重抽)
	// sit next to the status switch they belong to.
	mux.HandleFunc("POST /gatherings/{id}/prizes/{prizeID}/draw", h.drawWinner)
	mux.HandleFunc("POST /gatherings/{id}/prizes/{prizeID}/winners/{winnerID}/delete", h.deleteWinner)
}

// listPrizes renders the gathering's prize tiers in draw order, the
// quota total summed up in the header and each tier's winner names under
// its row. A ?draw= parameter from a refused draw shows as a banner.
func (h *Handler) listPrizes(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	// An unknown ?draw= value says nothing; it is not worth a banner over
	// tampered links.
	view, err := h.prizesView(r.Context(), acc, g, drawRefusal(r.URL.Query().Get("draw")).Error())
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "prizes", view)
}

// prizesState answers the list's 重新整理 button: the same body the page
// renders, as JSON, so a list left open picks up a status the host
// switched on the draw control page without a reload.
func (h *Handler) prizesState(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view, err := h.prizesView(r.Context(), acc, g, "")
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.renderPrizes(w, r, acc, view)
}

// prizesView assembles the list's body: the tiers in draw order, the
// winner records grouped per tier, the 限定群組 names and the quota total.
// banner is shown above the list, empty when there is nothing to report.
func (h *Handler) prizesView(ctx context.Context, acc *model.Account, g *model.Gathering, banner string) (web.PrizesView, error) {
	var prizes []model.Prize
	err := h.db.WithContext(ctx).
		Where("gathering_id = ?", g.ID).
		Order("position ASC, created_at ASC").
		Find(&prizes).Error
	if err != nil {
		return web.PrizesView{}, err
	}
	var winnerRows []model.Winner
	err = h.db.WithContext(ctx).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC, id ASC").
		Find(&winnerRows).Error
	if err != nil {
		return web.PrizesView{}, err
	}
	winners := make(map[uuid.UUID][]model.Winner)
	for _, winner := range winnerRows {
		winners[winner.PrizeID] = append(winners[winner.PrizeID], winner)
	}
	var groupIDs []uuid.UUID
	for _, prize := range prizes {
		if prize.GroupID != nil {
			groupIDs = append(groupIDs, *prize.GroupID)
		}
	}
	groupNames, err := guestGroupNames(h.db.WithContext(ctx), g.ID, groupIDs)
	if err != nil {
		return web.PrizesView{}, err
	}
	prizeGroups := make(map[uuid.UUID]string)
	total := 0
	for _, prize := range prizes {
		total += prize.Quantity
		if prize.GroupID != nil {
			prizeGroups[prize.ID] = groupNames[*prize.GroupID]
		}
	}
	return web.PrizesView{
		Nav:           h.navGathering(acc, g, "prizes"),
		Gathering:     *g,
		Prizes:        prizes,
		Winners:       winners,
		PrizeGroups:   prizeGroups,
		TotalQuantity: total,
		Error:         banner,
	}, nil
}

// renderPrizes writes the list's body as JSON, wrapped in an html field
// the page swaps in place. The fragment arrives escaped from
// html/template, so it is safe to inject.
func (h *Handler) renderPrizes(w http.ResponseWriter, r *http.Request, acc *model.Account, view web.PrizesView) {
	html, err := h.render.Fragment("prizes", "prizes-body", view)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(struct {
		HTML string `json:"html"`
	}{HTML: html}); err != nil {
		return
	}
}

// prizesResult answers one of the list's actions: the refreshed list as
// JSON for the page's fetch calls, or the redirect back to the list for a
// plain form post — the no-JavaScript fallback. banner only travels with
// the JSON answer; a refused draw on a plain post is redirected by
// redirectDrawRefused instead.
func (h *Handler) prizesResult(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, banner string) {
	if !wantsJSON(r) {
		http.Redirect(w, r, prizesPath(g.ID), http.StatusSeeOther)
		return
	}
	view, err := h.prizesView(r.Context(), acc, g, banner)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.renderPrizes(w, r, acc, view)
}

// newPrizeForm renders the blank create form.
func (h *Handler) newPrizeForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	h.renderPrizeForm(w, r, http.StatusOK, acc, g, createPrizeView(g.ID, web.PrizeForm{}))
}

// createPrize stores a prize tier submitted from the create form. A
// blank position appends the tier after the gathering's current last
// one. The list's random generator posts here too, one tier per call,
// and takes the refreshed list as its answer.
func (h *Handler) createPrize(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	f, msg := parsePrizeForm(r)
	if msg != "" {
		// The list's generators call create over the API with no form to
		// re-render, so the message travels as the list's banner instead.
		if wantsJSON(r) {
			h.prizesResult(w, r, acc, g, msg)
			return
		}
		h.renderPrizeFormError(w, r, acc, g, createPrizeView(g.ID, f.PrizeForm), msg)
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
			h.serverError(w, r, acc)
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
		if wantsJSON(r) {
			if errors.Is(err, errPrizeGroupMissing) {
				h.prizesResult(w, r, acc, g, prizeGroupMissingMessage)
				return
			}
			h.serverError(w, r, acc)
			return
		}
		h.prizeWriteError(w, r, acc, g, createPrizeView(g.ID, f.PrizeForm), err)
		return
	}
	h.prizesResult(w, r, acc, g, "")
}

// editPrizeForm renders the edit form pre-filled with the prize tier.
func (h *Handler) editPrizeForm(w http.ResponseWriter, r *http.Request) {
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
	h.renderPrizeForm(w, r, http.StatusOK, acc, g, editPrizeView(g.ID, prize.ID, formFromPrize(prize)))
}

// updatePrize saves the edit form over an existing prize tier. A blank
// position keeps the stored one.
func (h *Handler) updatePrize(w http.ResponseWriter, r *http.Request) {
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
	f, msg := parsePrizeForm(r)
	if msg != "" {
		h.renderPrizeFormError(w, r, acc, g, editPrizeView(g.ID, prize.ID, f.PrizeForm), msg)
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
		h.prizeWriteError(w, r, acc, g, editPrizeView(g.ID, prize.ID, f.PrizeForm), err)
		return
	}
	http.Redirect(w, r, prizesPath(g.ID), http.StatusSeeOther)
}

// errPrizeGroupMissing is writePrize's refusal of a 限定群組 that is not
// (or no longer) one of the gathering's guest groups.
var errPrizeGroupMissing = errors.New("prize group not in gathering")

// prizeGroupMissingMessage is errPrizeGroupMissing written for the host,
// shown on the form and as the list's banner alike.
const prizeGroupMissingMessage = "找不到所選的限定群組，請重新選擇。"

// writePrize creates or saves the prize tier and, when it is limited to a
// guest group, confirms in the same transaction that the group belongs to
// the gathering — the column carries no foreign key, see model.Prize. The
// write comes first so SQLite takes its write lock up front; the group
// check then holds a share lock until commit, so a group deleted at the
// same moment either rejects this write or clears it right after.
func (h *Handler) writePrize(ctx context.Context, gatheringID uuid.UUID, prize *model.Prize, create bool) error {
	return h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if create {
			err = tx.Create(prize).Error
		} else {
			err = tx.Save(prize).Error
		}
		if err != nil {
			return err
		}
		if prize.GroupID == nil {
			return nil
		}
		var found []model.GuestGroup
		err = tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id").
			Where("id = ? AND gathering_id = ?", *prize.GroupID, gatheringID).
			Limit(1).Find(&found).Error
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return errPrizeGroupMissing
		}
		return nil
	})
}

// prizeWriteError re-renders the form when the chosen 限定群組 is gone, and
// is a server error otherwise.
func (h *Handler) prizeWriteError(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, view web.PrizeFormView, err error) {
	if errors.Is(err, errPrizeGroupMissing) {
		h.renderPrizeFormError(w, r, acc, g, view, prizeGroupMissingMessage)
		return
	}
	h.serverError(w, r, acc)
}

// deletePrize removes one of the gathering's prize tiers.
func (h *Handler) deletePrize(w http.ResponseWriter, r *http.Request) {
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
	if err := h.db.WithContext(r.Context()).Delete(&model.Prize{}, prize.ID).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.prizesResult(w, r, acc, g, "")
}

// updatePrizeStatus switches one prize tier's draw status from the
// prize list's per-row controls (等待／等待抽獎／正在抽獎／已抽完). The posted
// value must be one of the model's statuses; anything else is tampering
// and gets a plain 404, like the gathering status route. Transitions are
// unrestricted so the host can correct a mistaken switch, with one rule:
// only one tier of a gathering is 正在抽獎 at a time, so putting a tier on
// stage takes the one already there off — see demoteDrawingPrizes.
func (h *Handler) updatePrizeStatus(w http.ResponseWriter, r *http.Request) {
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
	status := model.PrizeStatus(r.FormValue("status"))
	switch status {
	case model.PrizePending, model.PrizeWaiting, model.PrizeDrawing, model.PrizeDrawn:
	default:
		http.NotFound(w, r)
		return
	}
	if prize.Status != status {
		err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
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
			// A tier switched by hand is the host's own pick, not a random
			// one: clearing the nonce keeps the screen from playing the
			// 隨機下一份 reveal for it.
			return tx.Model(prize).
				Updates(map[string]any{"status": status, "random_token": ""}).Error
		})
		if err != nil {
			h.serverError(w, r, acc)
			return
		}
	}
	h.prizesResult(w, r, acc, g, "")
}

// demoteDrawingPrizes takes every 正在抽獎 tier of the gathering except
// keep off stage, so the tier the host is switching on is the only one
// being drawn. A tier whose quota its winners already cover moves on to
// 已抽完; one with open slots goes back to 等待抽獎 so the host can put it
// on stage again later.
func demoteDrawingPrizes(tx *gorm.DB, gatheringID, keep uuid.UUID) error {
	var staged []model.Prize
	err := tx.Where("gathering_id = ? AND status = ? AND id <> ?", gatheringID, model.PrizeDrawing, keep).
		Find(&staged).Error
	if err != nil {
		return err
	}
	for i := range staged {
		var drawn int64
		if err := tx.Model(&model.Winner{}).
			Where("prize_id = ?", staged[i].ID).
			Count(&drawn).Error; err != nil {
			return err
		}
		next := model.PrizeWaiting
		if int(drawn) >= staged[i].Quantity {
			next = model.PrizeDrawn
		}
		// The tier is off stage: any random-pick mark is stale, so it goes
		// with the status.
		if err := tx.Model(&staged[i]).
			Updates(map[string]any{"status": next, "random_token": ""}).Error; err != nil {
			return err
		}
	}
	return nil
}

// ownedPrize loads the prize addressed by the route, provided it belongs
// to the given gathering. A missing or foreign ID is a plain 404 so the
// response does not reveal whether the prize exists.
func (h *Handler) ownedPrize(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (*model.Prize, bool) {
	id, err := uuid.Parse(r.PathValue("prizeID"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var prize model.Prize
	err = h.db.WithContext(r.Context()).First(&prize, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &prize, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
}

// prizeForm is one parsed prize submission. Invalid submissions keep
// their raw field strings so the form can be re-rendered with the user's
// input.
type prizeForm struct {
	web.PrizeForm
	quantity   int
	position   *int
	drawMethod model.PrizeDrawMethod
	groupID    *uuid.UUID
}

// parsePrizeForm reads and validates the create/edit form. It returns
// the form (always, for re-rendering) and a user-facing error message,
// empty when the submission is valid. Quantity is capped at
// maxQuantity so a valid form always fits the column. A blank draw
// method falls back to 普通 and a blank 限定群組 opens the tier to
// everyone, so posts that predate the fields — such as the list page's
// random generator — keep working. Whether the group belongs to the
// gathering is checked when the tier is written.
func parsePrizeForm(r *http.Request) (prizeForm, string) {
	var f prizeForm
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.Quantity = strings.TrimSpace(r.FormValue("quantity"))
	f.Position = strings.TrimSpace(r.FormValue("position"))
	f.DrawMethod = strings.TrimSpace(r.FormValue("draw_method"))
	f.GroupID = strings.TrimSpace(r.FormValue("group_id"))

	if f.Name == "" {
		return f, "請輸入獎品名稱。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "獎品名稱不得超過 255 字。"
	}
	if f.Quantity == "" {
		return f, "請輸入名額。"
	}
	quantity, err := strconv.Atoi(f.Quantity)
	if err != nil || quantity < 1 {
		return f, "名額必須是 1 以上的整數。"
	}
	if quantity > maxQuantity {
		return f, "名額不得超過 9999。"
	}
	f.quantity = quantity

	if f.Position != "" {
		pos, err := strconv.Atoi(f.Position)
		if err != nil || pos < 0 {
			return f, "順序必須是 0 以上的整數。"
		}
		f.position = &pos
	}

	method, ok := parsePrizeDrawMethod(f.DrawMethod)
	if !ok {
		return f, "抽獎方法必須是普通或群組。"
	}
	f.drawMethod = method

	if f.GroupID != "" {
		id, err := uuid.Parse(f.GroupID)
		if err != nil || id == uuid.Nil {
			return f, "找不到所選的限定群組，請重新選擇。"
		}
		f.groupID = &id
	}
	return f, ""
}

// parsePrizeDrawMethod resolves a submitted draw method value, blank
// meaning the default 普通. ok is false for a value the form never offers.
func parsePrizeDrawMethod(value string) (model.PrizeDrawMethod, bool) {
	if value == "" {
		return prizeDrawMethods[0], true
	}
	for _, known := range prizeDrawMethods {
		if model.PrizeDrawMethod(value) == known {
			return known, true
		}
	}
	return "", false
}

// prizesPath is the prize management page of one gathering.
func prizesPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/prizes"
}

// createPrizeView builds the view for the create form.
func createPrizeView(gatheringID uuid.UUID, f web.PrizeForm) web.PrizeFormView {
	return web.PrizeFormView{
		GatheringID: gatheringID,
		Form:        f,
		DrawMethods: prizeDrawMethods,
		Action:      prizesPath(gatheringID),
		Title:       "新增獎品",
		SubmitLabel: "新增獎品",
	}
}

// editPrizeView builds the view for the edit form of one prize tier.
func editPrizeView(gatheringID, prizeID uuid.UUID, f web.PrizeForm) web.PrizeFormView {
	action := prizesPath(gatheringID) + "/" + prizeID.String()
	return web.PrizeFormView{
		GatheringID:  gatheringID,
		Form:         f,
		DrawMethods:  prizeDrawMethods,
		Action:       action,
		Title:        "編輯獎品",
		SubmitLabel:  "儲存變更",
		DeleteAction: action + "/delete",
	}
}

// formFromPrize prefills the edit form's raw field values.
func formFromPrize(prize *model.Prize) web.PrizeForm {
	f := web.PrizeForm{
		Name:       prize.Name,
		Quantity:   strconv.Itoa(prize.Quantity),
		Position:   strconv.Itoa(prize.Position),
		DrawMethod: string(prize.DrawMethod),
	}
	if prize.GroupID != nil {
		f.GroupID = prize.GroupID.String()
	}
	return f
}

// renderPrizeForm renders the create/edit form with the gathering's guest
// groups filling the 限定群組 select.
func (h *Handler) renderPrizeForm(w http.ResponseWriter, r *http.Request, status int, acc *model.Account, g *model.Gathering, view web.PrizeFormView) {
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("created_at ASC, id ASC").
		Find(&view.Groups).Error
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	view.Nav = h.navGathering(acc, g, "prizes")
	h.render.Render(w, status, "prize_form", view)
}

// renderPrizeFormError re-renders the form with a validation message.
func (h *Handler) renderPrizeFormError(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, view web.PrizeFormView, msg string) {
	view.Error = msg
	h.renderPrizeForm(w, r, http.StatusUnprocessableEntity, acc, g, view)
}
