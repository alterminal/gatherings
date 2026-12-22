package gatherings

// Shared machinery behind the prize (獎品) management routes. The pages
// themselves — the tier list, the create/edit form and the import — were
// migrated to the React front end: their GET routes serve the SPA shell
// (see Register) and their data travels over the JSON API in
// api_prizes.go. What remains here is the code both sides share: the
// form parsing and validation, the transactional write with its 限定群組
// check, the status switch's one-tier-on-stage rule and the routes that
// still answer from Go — the draw control page's 抽出一位 form post and the
// import template download.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/model"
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

// registerPrizeRoutes mounts the prize routes that still answer from Go.
// They nest under /gatherings/{id} and reuse the {id} segment name the
// gathering routes already registered; the prize's own segment is
// {prizeID}.
func (h *Handler) registerPrizeRoutes(mux *http.ServeMux) {
	// The draw control page (抽獎控制) is still a Go template and its
	// 抽出一位 button posts here; the React prize list draws over the JSON
	// API instead.
	mux.HandleFunc("POST /gatherings/{id}/prizes/{prizeID}/draw", h.drawWinner)
	// The React import page links the template download; it is a plain
	// file response, like the guest import's template.
	mux.HandleFunc("GET /gatherings/{id}/prizes/import/template", h.prizesImportTemplate)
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

// prizeForm is one parsed prize submission, its raw field strings kept
// beside the parsed values.
type prizeForm struct {
	Name       string
	Quantity   string
	Position   string
	DrawMethod string
	GroupID    string

	quantity   int
	position   *int
	drawMethod model.PrizeDrawMethod
	groupID    *uuid.UUID
}

// parsePrizeForm reads and validates the create/edit submission. It
// returns the parsed form and a user-facing error message, empty when the
// submission is valid. Quantity is capped at maxQuantity so a valid form
// always fits the column. A blank draw method falls back to 普通 and a
// blank 限定群組 opens the tier to everyone, so posts that predate the
// fields — such as the test-data page's random generator — keep working.
// Whether the group belongs to the gathering is checked when the tier is
// written.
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

// prizesPath is the prize management page of one gathering — a route the
// React front end owns; the draw's plain-form fallback still redirects
// there.
func prizesPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/prizes"
}
