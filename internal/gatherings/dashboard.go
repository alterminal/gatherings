package gatherings

// This file loads the statistics shown on the dashboard (現場總覽) of one
// of the account's gatherings; the JSON API in api.go serves them to the
// React front end.

import (
	"context"
	"time"

	"gatherings/internal/model"
)

// 簽到與受邀數按賓客筆數計算；座位統計獨立加總 PersonCount。
type dashboardGuests struct {
	GuestTotal  int64
	CheckedIn   int64
	Seated      int64
	PersonTotal int64 // 僅供座位安排使用的總人數。
}

type dashboardTables struct {
	TableCount int64
	TotalSeats int64
}

type dashboardGifts struct {
	GiftCount     int64
	CashGiftCount int64
	GiftTotal     int64
}

type dashboardPrizes struct {
	PrizeCount    int64
	PrizeQuantity int64
	// WinnerCount is how many of the quotas have been drawn already.
	WinnerCount int64
}

// dashboardStats is one gathering's live statistics: check-in progress,
// seating, the gift ledger and the prize quota, plus the latest arrivals.
type dashboardStats struct {
	Guests         dashboardGuests
	Tables         dashboardTables
	Gifts          dashboardGifts
	Prizes         dashboardPrizes
	OverfullTables int64
	RecentCheckins []model.Guest
	UpdatedAt      time.Time
}

// loadDashboard reads the dashboard statistics for one gathering.
func (h *Handler) loadDashboard(ctx context.Context, g *model.Gathering) (dashboardStats, error) {
	var stats dashboardStats

	err := h.db.WithContext(ctx).Model(&model.Guest{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS guest_total, COUNT(checkin_at) AS checked_in, COALESCE(SUM(person_count), 0) AS person_total, COALESCE(SUM(CASE WHEN table_id IS NOT NULL THEN person_count ELSE 0 END), 0) AS seated").
		Scan(&stats.Guests).Error
	if err != nil {
		return stats, err
	}

	err = h.db.WithContext(ctx).Model(&model.Table{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS table_count, COALESCE(SUM(seats), 0) AS total_seats").
		Scan(&stats.Tables).Error
	if err != nil {
		return stats, err
	}

	err = h.db.WithContext(ctx).Model(&model.Gift{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS gift_count, COUNT(amount) AS cash_gift_count, COALESCE(SUM(amount), 0) AS gift_total").
		Scan(&stats.Gifts).Error
	if err != nil {
		return stats, err
	}

	err = h.db.WithContext(ctx).Model(&model.Prize{}).
		Where("gathering_id = ?", g.ID).
		Select("COUNT(*) AS prize_count, COALESCE(SUM(quantity), 0) AS prize_quantity").
		Scan(&stats.Prizes).Error
	if err != nil {
		return stats, err
	}
	err = h.db.WithContext(ctx).Model(&model.Winner{}).
		Where("gathering_id = ?", g.ID).
		Count(&stats.Prizes.WinnerCount).Error
	if err != nil {
		return stats, err
	}

	// 入座人數合計超過座位數時僅提示，不視為無效安排。
	err = h.db.WithContext(ctx).Raw(`
		SELECT COUNT(*) FROM (
			SELECT t.id
			FROM gathering_tables AS t
			LEFT JOIN gathering_guests AS gu ON gu.table_id = t.id
			WHERE t.gathering_id = ?
			GROUP BY t.id, t.seats
			HAVING COALESCE(SUM(gu.person_count), 0) > t.seats
		) AS overfull`, g.ID).Scan(&stats.OverfullTables).Error
	if err != nil {
		return stats, err
	}

	err = h.db.WithContext(ctx).
		Where("gathering_id = ? AND checkin_at IS NOT NULL", g.ID).
		Order("checkin_at DESC").
		Limit(6).
		Find(&stats.RecentCheckins).Error
	if err != nil {
		return stats, err
	}

	stats.UpdatedAt = time.Now()
	return stats, nil
}
