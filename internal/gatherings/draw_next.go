package gatherings

// This file adds 隨機下一份 to the draw control page (抽獎控制): one tap
// picks a tier at random among those still to be drawn and puts it on
// stage — the same 正在抽獎 state the prize list's per-row switch sets, so
// the big screen (大屏) and every other open page follow it as usual. The
// host therefore never has to leave the phone page to decide which prize
// comes next, and the decision is the room's rather than the host's.
//
// The pick is marked with a nonce on the tier (Prize.RandomToken), so the
// screen can tell a random pick from a hand switch and plays the random
// prize's reveal — the card's name flashing through the tiers still to be
// drawn before it settles on the one that won the pick.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math/big"
	"net/http"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/model"
)

// errNextNone is why a random pick staged nothing: every other tier has
// either been drawn or has no guest left who could win it.
var errNextNone = drawRefusal("next-none")

// nextPrizeCandidates lists the tiers 隨機下一份 may put on stage: the
// gathering's tiers still waiting to be drawn (等待 or 等待抽獎, in draw
// order) whose quota still has an open slot and whose pool still holds a
// guest — a tier nobody could win, or one already handed out, is not a
// candidate. The tier currently 正在抽獎 is not among them: it is not
// waiting, and picking it again would stage nothing.
func nextPrizeCandidates(db *gorm.DB, gatheringID uuid.UUID) ([]model.Prize, error) {
	var prizes []model.Prize
	err := db.
		Where("gathering_id = ? AND status IN ?", gatheringID,
			[]model.PrizeStatus{model.PrizePending, model.PrizeWaiting}).
		Order("position ASC, created_at ASC, id ASC").
		Find(&prizes).Error
	if err != nil {
		return nil, err
	}
	if len(prizes) == 0 {
		return nil, nil
	}
	// How many winners each tier already recorded, counted in one read
	// rather than a query per tier.
	var winners []model.Winner
	err = db.Select("prize_id").
		Where("gathering_id = ?", gatheringID).
		Find(&winners).Error
	if err != nil {
		return nil, err
	}
	drawn := make(map[uuid.UUID]int, len(winners))
	for _, winner := range winners {
		drawn[winner.PrizeID]++
	}
	// Pools are per 限定群組; tiers sharing a restriction — or none —
	// share one pool query, as on the screen.
	pools := make(map[uuid.UUID]int)
	candidates := make([]model.Prize, 0, len(prizes))
	for _, prize := range prizes {
		if drawn[prize.ID] >= prize.Quantity {
			continue
		}
		key := uuid.Nil
		if prize.GroupID != nil {
			key = *prize.GroupID
		}
		size, ok := pools[key]
		if !ok {
			pool, err := drawPool(db, gatheringID, prize.GroupID)
			if err != nil {
				return nil, err
			}
			size = len(pool)
			pools[key] = size
		}
		if size == 0 {
			continue
		}
		candidates = append(candidates, prize)
	}
	return candidates, nil
}

// stageRandomPrize puts one tier chosen at random on stage (正在抽獎): it
// demotes the tier already there exactly like a hand switch does — the
// demoted tier moves on to 已抽完 when its winners cover its quota and
// back to 等待抽獎 otherwise — and marks the new one with a fresh nonce so
// the screen plays the random reveal. The whole pick runs in one
// transaction with the gathering locked, so it cannot race a second pick
// or a manual switch into leaving two tiers on stage.
func (h *Handler) stageRandomPrize(ctx context.Context, g *model.Gathering) (*model.Prize, error) {
	var picked model.Prize
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the gathering the way a status switch does: the
		// one-tier-on-stage rule is enforced under this lock.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").Take(&model.Gathering{}, "id = ?", g.ID).Error; err != nil {
			return err
		}
		candidates, err := nextPrizeCandidates(tx, g.ID)
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			return errNextNone
		}
		// The pick is crypto-random: which prize comes next is the
		// room's draw, so it must not be predictable.
		i, err := rand.Int(rand.Reader, big.NewInt(int64(len(candidates))))
		if err != nil {
			return err
		}
		picked = candidates[i.Int64()]
		token, err := newRandomToken()
		if err != nil {
			return err
		}
		if err := demoteDrawingPrizes(tx, g.ID, picked.ID); err != nil {
			return err
		}
		return tx.Model(&model.Prize{}).Where("id = ?", picked.ID).
			Updates(map[string]any{"status": model.PrizeDrawing, "random_token": token}).Error
	})
	if err != nil {
		return nil, err
	}
	picked.Status = model.PrizeDrawing
	return &picked, nil
}

// newRandomToken mints the nonce marking one random pick: 16 random bytes,
// hex encoded to the column's 32 characters.
func newRandomToken() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// stageNextPrize answers the draw control page's 隨機下一份 button: a
// random tier goes on stage and the page gets its refreshed body back, so
// the phone swaps it in place; a plain form post is redirected back to the
// same page. With no candidate left the refusal travels as the body's
// banner (or the ?draw= redirect parameter) and nothing is staged.
func (h *Handler) stageNextPrize(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	refusal := drawRefusal("")
	if _, err := h.stageRandomPrize(r.Context(), g); err != nil {
		if !errors.Is(err, errNextNone) {
			h.serverError(w, r, acc)
			return
		}
		refusal = errNextNone
	}
	if !wantsJSON(r) {
		target := drawControlPath(g.ID)
		if refusal != "" {
			target += "?draw=" + string(refusal)
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	view, err := h.drawControlView(r.Context(), g, refusal)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.renderDrawControl(w, r, acc, view)
}
