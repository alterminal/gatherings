package model

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCreateGathering(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "owner@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}

	// PostgreSQL stores timestamps with microsecond precision; truncate so
	// the round-trip comparison below is exact.
	startsAt := time.Now().Truncate(time.Microsecond)
	endsAt := startsAt.Add(4 * time.Hour)
	g := Gathering{
		OwnerID:     owner.ID,
		Name:        "年終尾牙",
		Description: strptr("Annual company celebration"),
		StartsAt:    &startsAt,
		EndsAt:      &endsAt,
	}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	if g.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	var got Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.OwnerID != owner.ID {
		t.Errorf("OwnerID = %v, want %v", got.OwnerID, owner.ID)
	}
	if got.Name != "年終尾牙" {
		t.Errorf("Name = %q, want %q", got.Name, "年終尾牙")
	}
	if got.Description == nil || *got.Description != "Annual company celebration" {
		t.Errorf("Description = %v, want the stored note", got.Description)
	}
	if !got.StartsAt.Equal(startsAt) {
		t.Errorf("StartsAt = %v, want %v", got.StartsAt, startsAt)
	}
	if !got.EndsAt.Equal(endsAt) {
		t.Errorf("EndsAt = %v, want %v", got.EndsAt, endsAt)
	}
	if got.Status != GatheringNotStarted {
		t.Errorf("Status = %q, want %q", got.Status, GatheringNotStarted)
	}

	// A gathering with no schedule at all is also valid.
	bare := Gathering{OwnerID: owner.ID, Name: "Untitled"}
	if err := db.Create(&bare).Error; err != nil {
		t.Fatalf("create gathering without schedule: %v", err)
	}
}

// TestGatheringStatusLabels pins each status to the Chinese label the
// pages show, so adding a stage cannot silently render as 未開始.
func TestGatheringStatusLabels(t *testing.T) {
	for _, tc := range []struct {
		status GatheringStatus
		want   string
	}{
		{GatheringNotStarted, "未開始"},
		{GatheringStarted, "已開始"},
		{GatheringDrawing, "抽獎中"},
		{GatheringEnded, "已結束"},
	} {
		if got := tc.status.Label(); got != tc.want {
			t.Errorf("Label(%q) = %q, want %q", tc.status, got, tc.want)
		}
	}
	if got := GatheringStatus("unknown").Label(); got != "未開始" {
		t.Errorf("Label(unknown) = %q, want the default %q", got, "未開始")
	}
}

func TestGatheringRequiresExistingOwner(t *testing.T) {
	db := testDB(t)

	g := Gathering{OwnerID: uuid.New(), Name: "Orphan"}
	if err := db.Create(&g).Error; err == nil {
		t.Fatal("expected gathering with unknown owner to be rejected by the foreign key")
	}
}

func TestDeleteOwnerCascadesGatherings(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "gone@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	keep := Account{Email: "stay@example.com"}
	if err := db.Create(&keep).Error; err != nil {
		t.Fatalf("create other owner: %v", err)
	}
	for _, name := range []string{"婚宴", "尾牙"} {
		if err := db.Create(&Gathering{OwnerID: owner.ID, Name: name}).Error; err != nil {
			t.Fatalf("create gathering %q: %v", name, err)
		}
	}
	if err := db.Create(&Gathering{OwnerID: keep.ID, Name: "保留"}).Error; err != nil {
		t.Fatalf("create other owner's gathering: %v", err)
	}

	if err := db.Delete(&owner).Error; err != nil {
		t.Fatalf("delete owner: %v", err)
	}

	var count int64
	if err := db.Model(&Gathering{}).Where("owner_id = ?", owner.ID).Count(&count).Error; err != nil {
		t.Fatalf("count owner's gatherings: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned gatherings after owner delete = %d, want 0", count)
	}
	if err := db.Model(&Gathering{}).Where("owner_id = ?", keep.ID).Count(&count).Error; err != nil {
		t.Fatalf("count other owner's gatherings: %v", err)
	}
	if count != 1 {
		t.Errorf("other owner's gatherings = %d, want 1", count)
	}
}

// The 中獎煙花大小 the form and the import accept is bounded; anything else
// falls back to the nearest bound, and an unset value reads as the default.
func TestFireworksMultiplier(t *testing.T) {
	cases := []struct {
		scale float64
		want  float64
	}{
		{0, DefaultFireworksScale},
		{0.2, MinFireworksScale},
		{0.5, 0.5},
		{1.3, 1.3},
		{MaxFireworksScale, MaxFireworksScale},
		{9, MaxFireworksScale},
	}
	for _, tc := range cases {
		g := Gathering{FireworksScale: tc.scale}
		if got := g.FireworksMultiplier(); got != tc.want {
			t.Errorf("FireworksMultiplier(%v) = %v, want %v", tc.scale, got, tc.want)
		}
	}

	// A fresh row keeps the column's default of one.
	db := testDB(t)
	owner := Account{Email: "scale@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "煙花測試"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	var got Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.FireworksScale != DefaultFireworksScale {
		t.Errorf("FireworksScale = %v, want the default %v", got.FireworksScale, DefaultFireworksScale)
	}
}

// The 中獎煙花火花數 is bounded the same way: out-of-range values clamp to
// the nearest bound and an unset value reads as the default.
func TestFireworksSparkCount(t *testing.T) {
	cases := []struct {
		sparks int
		want   int
	}{
		{0, DefaultFireworksSparks},
		{3, MinFireworksSparks},
		{MinFireworksSparks, MinFireworksSparks},
		{120, 120},
		{MaxFireworksSparks, MaxFireworksSparks},
		{999, MaxFireworksSparks},
	}
	for _, tc := range cases {
		g := Gathering{FireworksSparks: tc.sparks}
		if got := g.FireworksSparkCount(); got != tc.want {
			t.Errorf("FireworksSparkCount(%v) = %v, want %v", tc.sparks, got, tc.want)
		}
	}

	db := testDB(t)
	owner := Account{Email: "sparks@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "火花測試"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	var got Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.FireworksSparks != DefaultFireworksSparks {
		t.Errorf("FireworksSparks = %v, want the default %v", got.FireworksSparks, DefaultFireworksSparks)
	}
}

// The 中獎煙花火花大小 is bounded like the other two: out-of-range values
// clamp to the nearest bound and an unset value reads as the default.
func TestFireworksSparkMultiplier(t *testing.T) {
	cases := []struct {
		scale float64
		want  float64
	}{
		{0, DefaultFireworksSparkScale},
		{0.2, MinFireworksSparkScale},
		{MinFireworksSparkScale, MinFireworksSparkScale},
		{2.2, 2.2},
		{MaxFireworksSparkScale, MaxFireworksSparkScale},
		{9, MaxFireworksSparkScale},
	}
	for _, tc := range cases {
		g := Gathering{FireworksSparkScale: tc.scale}
		if got := g.FireworksSparkMultiplier(); got != tc.want {
			t.Errorf("FireworksSparkMultiplier(%v) = %v, want %v", tc.scale, got, tc.want)
		}
	}

	db := testDB(t)
	owner := Account{Email: "spark-scale@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "火花大小測試"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	var got Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.FireworksSparkScale != DefaultFireworksSparkScale {
		t.Errorf("FireworksSparkScale = %v, want the default %v", got.FireworksSparkScale, DefaultFireworksSparkScale)
	}
}

// A gathering's timezone resolves to the zone's location; an unset or
// unknown zone keeps the server's local zone so old rows still render.
func TestGatheringLocation(t *testing.T) {
	taipei, err := time.LoadLocation("Asia/Taipei")
	if err != nil {
		t.Fatalf("load Asia/Taipei: %v", err)
	}
	if got := (Gathering{TimeZone: "Asia/Taipei"}).Location(); got.String() != taipei.String() {
		t.Errorf("Location() = %q, want Asia/Taipei", got)
	}
	for _, zone := range []string{"", "Not/AZone"} {
		if got := (Gathering{TimeZone: zone}).Location(); got != time.Local {
			t.Errorf("Location(%q) = %q, want the server's local zone", zone, got)
		}
	}

	// The zone survives the database round trip.
	db := testDB(t)
	owner := Account{Email: "timezone@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "跨時區活動", TimeZone: "Europe/London"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	var got Gathering
	if err := db.First(&got, g.ID).Error; err != nil {
		t.Fatalf("reload gathering: %v", err)
	}
	if got.TimeZone != "Europe/London" {
		t.Errorf("TimeZone = %q, want Europe/London", got.TimeZone)
	}
}
