package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestCreatePrize(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// The two shapes a tier takes: a single grand prize and a tier many
	// guests each win one of.
	grand := Prize{GatheringID: g.ID, Name: "頭獎：iPhone 17", Quantity: 1, Position: 3}
	if err := db.Create(&grand).Error; err != nil {
		t.Fatalf("create grand prize: %v", err)
	}
	if grand.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}
	mugs := Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1, DrawMethod: PrizeDrawGroup}
	if err := db.Create(&mugs).Error; err != nil {
		t.Fatalf("create mug tier: %v", err)
	}

	var gotGrand Prize
	if err := db.First(&gotGrand, grand.ID).Error; err != nil {
		t.Fatalf("reload grand prize: %v", err)
	}
	if gotGrand.GatheringID != g.ID {
		t.Errorf("GatheringID = %v, want %v", gotGrand.GatheringID, g.ID)
	}
	if gotGrand.Name != "頭獎：iPhone 17" {
		t.Errorf("Name = %q, want 頭獎：iPhone 17", gotGrand.Name)
	}
	if gotGrand.Quantity != 1 {
		t.Errorf("Quantity = %d, want 1", gotGrand.Quantity)
	}
	if gotGrand.Position != 3 {
		t.Errorf("Position = %d, want 3", gotGrand.Position)
	}
	if gotGrand.Status != PrizePending {
		t.Errorf("Status = %q, want %q (database default)", gotGrand.Status, PrizePending)
	}
	if gotGrand.DrawMethod != PrizeDrawNormal {
		t.Errorf("DrawMethod = %q, want %q (database default)", gotGrand.DrawMethod, PrizeDrawNormal)
	}

	var gotMugs Prize
	if err := db.First(&gotMugs, mugs.ID).Error; err != nil {
		t.Fatalf("reload mug tier: %v", err)
	}
	if gotMugs.Quantity != 10 {
		t.Errorf("Quantity = %d, want 10", gotMugs.Quantity)
	}
	if gotMugs.DrawMethod != PrizeDrawGroup {
		t.Errorf("DrawMethod = %q, want %q", gotMugs.DrawMethod, PrizeDrawGroup)
	}
}

func TestPrizeRequiresPositiveQuantity(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	// A tier with no seats to win says nothing; the check constraint
	// rejects it outright, along with negative quantities.
	for _, quantity := range []int{0, -1} {
		prize := Prize{GatheringID: g.ID, Name: "空氣獎", Quantity: quantity, Position: 1}
		if err := db.Create(&prize).Error; err == nil {
			t.Fatalf("expected prize with quantity %d to be rejected", quantity)
		}
	}
}

func TestPrizeRequiresExistingGathering(t *testing.T) {
	db := testDB(t)

	prize := Prize{GatheringID: uuid.New(), Name: "幽靈獎", Quantity: 1, Position: 1}
	if err := db.Create(&prize).Error; err == nil {
		t.Fatal("expected prize with unknown gathering to be rejected by the foreign key")
	}
}

func TestPrizesSortedByPosition(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	party := Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&party).Error; err != nil {
		t.Fatalf("create party: %v", err)
	}
	other := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create other gathering: %v", err)
	}

	// A lottery is drawn small prize first, 頭獎 last. Insert out of
	// order and interleave the other gathering's prize to check both the
	// sort and the per-gathering isolation.
	for _, prize := range []Prize{
		{GatheringID: party.ID, Name: "頭獎：iPhone 17", Quantity: 1, Position: 3},
		{GatheringID: party.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1},
		{GatheringID: other.ID, Name: "別場的獎", Quantity: 1, Position: 0},
		{GatheringID: party.ID, Name: "二獎：耳機", Quantity: 3, Position: 2},
	} {
		if err := db.Create(&prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}

	var got []Prize
	err := db.Where("gathering_id = ?", party.ID).
		Order("position ASC, created_at ASC").
		Find(&got).Error
	if err != nil {
		t.Fatalf("list prizes: %v", err)
	}
	want := []string{"三獎：保溫杯", "二獎：耳機", "頭獎：iPhone 17"}
	if len(got) != len(want) {
		t.Fatalf("got %d prizes, want %d", len(got), len(want))
	}
	for i, name := range want {
		if got[i].Name != name {
			t.Errorf("prize %d = %q, want %q", i, got[i].Name, name)
		}
	}
}

func TestDeleteGatheringCascadesPrizes(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "gone@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	doomed := Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&doomed).Error; err != nil {
		t.Fatalf("create doomed gathering: %v", err)
	}
	keep := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&keep).Error; err != nil {
		t.Fatalf("create kept gathering: %v", err)
	}
	for _, prize := range []Prize{
		{GatheringID: doomed.ID, Name: "頭獎：iPhone 17", Quantity: 1, Position: 2},
		{GatheringID: doomed.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1},
		{GatheringID: keep.ID, Name: "保留獎", Quantity: 1, Position: 1},
	} {
		if err := db.Create(&prize).Error; err != nil {
			t.Fatalf("create prize %q: %v", prize.Name, err)
		}
	}

	if err := db.Delete(&doomed).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&Prize{}).Where("gathering_id = ?", doomed.ID).Count(&count).Error; err != nil {
		t.Fatalf("count deleted gathering's prizes: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned prizes after gathering delete = %d, want 0", count)
	}
	if err := db.Model(&Prize{}).Where("gathering_id = ?", keep.ID).Count(&count).Error; err != nil {
		t.Fatalf("count kept gathering's prizes: %v", err)
	}
	if count != 1 {
		t.Errorf("kept gathering's prizes = %d, want 1", count)
	}
}
