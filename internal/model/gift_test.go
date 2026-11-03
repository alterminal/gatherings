package model

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCreateGift(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	guest := Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "1111"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}

	// The two ledger shapes: a cash envelope linked to its giver on the
	// guest list, and a walk-in present with no roster entry behind it.
	envelope := Gift{GatheringID: g.ID, GuestID: &guest.ID, Name: "王小明", Amount: int64ptr(6000)}
	if err := db.Create(&envelope).Error; err != nil {
		t.Fatalf("create cash gift: %v", err)
	}
	if envelope.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}
	present := Gift{GatheringID: g.ID, Name: "陳大同", Description: strptr("花瓶一對")}
	if err := db.Create(&present).Error; err != nil {
		t.Fatalf("create non-cash gift: %v", err)
	}

	// Reload into fresh structs: First adds a populated dest's primary
	// key to the conditions, so reusing one var would search for an ID
	// matching both rows at once.
	var gotEnvelope Gift
	if err := db.First(&gotEnvelope, envelope.ID).Error; err != nil {
		t.Fatalf("reload cash gift: %v", err)
	}
	if gotEnvelope.GuestID == nil || *gotEnvelope.GuestID != guest.ID {
		t.Errorf("GuestID = %v, want %s", gotEnvelope.GuestID, guest.ID)
	}
	if gotEnvelope.Amount == nil || *gotEnvelope.Amount != 6000 {
		t.Errorf("Amount = %v, want 6000", gotEnvelope.Amount)
	}
	if gotEnvelope.Description != nil {
		t.Errorf("Description = %v, want nil", gotEnvelope.Description)
	}

	var gotPresent Gift
	if err := db.First(&gotPresent, present.ID).Error; err != nil {
		t.Fatalf("reload non-cash gift: %v", err)
	}
	if gotPresent.Amount != nil {
		t.Errorf("Amount = %v, want nil", gotPresent.Amount)
	}
	if gotPresent.Description == nil || *gotPresent.Description != "花瓶一對" {
		t.Errorf("Description = %v, want 花瓶一對", gotPresent.Description)
	}
}

func TestGiftRequiresAmountOrDescription(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// A ledger line recording neither money nor what was given says
	// nothing; the check constraint rejects it outright.
	empty := Gift{GatheringID: g.ID, Name: "空手"}
	if err := db.Create(&empty).Error; err == nil {
		t.Fatal("expected gift with neither amount nor description to be rejected")
	}
}

func TestGiftRequiresExistingGathering(t *testing.T) {
	db := testDB(t)

	gift := Gift{GatheringID: uuid.New(), Name: "幽靈禮", Amount: int64ptr(600)}
	if err := db.Create(&gift).Error; err == nil {
		t.Fatal("expected gift with unknown gathering to be rejected by the foreign key")
	}
}

func TestDeleteGuestKeepsGift(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	guest := Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "1111"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	gift := Gift{GatheringID: g.ID, GuestID: &guest.ID, Name: "王小明", Amount: int64ptr(6000)}
	if err := db.Create(&gift).Error; err != nil {
		t.Fatalf("create gift: %v", err)
	}

	// Deleting the guest must not take the ledger line with it: the
	// entry outlives the roster, unlinked but still self-contained.
	if err := db.Delete(&Guest{}, guest.ID).Error; err != nil {
		t.Fatalf("delete guest: %v", err)
	}

	var got Gift
	if err := db.First(&got, gift.ID).Error; err != nil {
		t.Fatalf("gift disappeared with its guest: %v", err)
	}
	if got.GuestID != nil {
		t.Errorf("GuestID after guest delete = %v, want nil", got.GuestID)
	}
	if got.Name != "王小明" {
		t.Errorf("Name after guest delete = %q, want 王小明", got.Name)
	}
}

func TestGiftsSortedByCreatedAt(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	banquet := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&banquet).Error; err != nil {
		t.Fatalf("create banquet: %v", err)
	}
	other := Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}

	// A ledger is read in the order gifts arrived. CreatedAt is set
	// explicitly (GORM only autofills it when zero) and truncated to
	// PostgreSQL's microsecond precision so the round trip is exact;
	// insert out of order and interleave the other gathering to check
	// both the sort and the per-gathering isolation.
	base := time.Now().Truncate(time.Microsecond)
	for _, gift := range []Gift{
		{GatheringID: banquet.ID, Name: "後來的", Amount: int64ptr(3600), CreatedAt: base.Add(2 * time.Minute)},
		{GatheringID: banquet.ID, Name: "最早的", Amount: int64ptr(6000), CreatedAt: base},
		{GatheringID: other.ID, Name: "別場的", Amount: int64ptr(1200), CreatedAt: base.Add(time.Minute)},
		{GatheringID: banquet.ID, Name: "中間的", Description: strptr("花瓶一對"), CreatedAt: base.Add(time.Minute)},
	} {
		if err := db.Create(&gift).Error; err != nil {
			t.Fatalf("create gift %q: %v", gift.Name, err)
		}
	}

	var got []Gift
	err := db.Where("gathering_id = ?", banquet.ID).
		Order("created_at ASC, id ASC").
		Find(&got).Error
	if err != nil {
		t.Fatalf("list gifts: %v", err)
	}
	want := []string{"最早的", "中間的", "後來的"}
	if len(got) != len(want) {
		t.Fatalf("got %d gifts, want %d", len(got), len(want))
	}
	for i, name := range want {
		if got[i].Name != name {
			t.Errorf("gift %d = %q, want %q", i, got[i].Name, name)
		}
	}
}

func TestDeleteGatheringCascadesGifts(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "gone@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	doomed := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&doomed).Error; err != nil {
		t.Fatalf("create doomed gathering: %v", err)
	}
	keep := Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&keep).Error; err != nil {
		t.Fatalf("create kept gathering: %v", err)
	}
	for _, gift := range []Gift{
		{GatheringID: doomed.ID, Name: "王小明", Amount: int64ptr(6000)},
		{GatheringID: doomed.ID, Name: "李小美", Description: strptr("花瓶一對")},
		{GatheringID: keep.ID, Name: "陳大同", Amount: int64ptr(3600)},
	} {
		if err := db.Create(&gift).Error; err != nil {
			t.Fatalf("create gift %q: %v", gift.Name, err)
		}
	}

	if err := db.Delete(&doomed).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&Gift{}).Where("gathering_id = ?", doomed.ID).Count(&count).Error; err != nil {
		t.Fatalf("count deleted gathering's gifts: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned gifts after gathering delete = %d, want 0", count)
	}
	if err := db.Model(&Gift{}).Where("gathering_id = ?", keep.ID).Count(&count).Error; err != nil {
		t.Fatalf("count kept gathering's gifts: %v", err)
	}
	if count != 1 {
		t.Errorf("kept gathering's gifts = %d, want 1", count)
	}
}

func int64ptr(v int64) *int64 { return &v }
