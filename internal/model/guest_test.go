package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestCreateGuest(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	guest := Guest{GatheringID: g.ID, Name: "王小明", Password: "WX-4821"}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	if guest.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	// The check-in lookup path: within a gathering, one code names
	// exactly one guest.
	var got Guest
	err := db.Where("gathering_id = ? AND password = ?", g.ID, "WX-4821").
		First(&got).Error
	if err != nil {
		t.Fatalf("find guest by gathering and password: %v", err)
	}
	if got.Name != "王小明" {
		t.Errorf("Name = %q, want %q", got.Name, "王小明")
	}
}

func TestDuplicatePasswordRejectedWithinGathering(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	banquet := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&banquet).Error; err != nil {
		t.Fatalf("create banquet: %v", err)
	}
	reunion := Gathering{OwnerID: owner.ID, Name: "同學會"}
	if err := db.Create(&reunion).Error; err != nil {
		t.Fatalf("create reunion: %v", err)
	}

	first := Guest{GatheringID: banquet.ID, Name: "王小明", Password: "4821"}
	if err := db.Create(&first).Error; err != nil {
		t.Fatalf("create first guest: %v", err)
	}

	// A second guest in the same gathering claiming the same code must
	// fail, whoever the guest is.
	dup := Guest{GatheringID: banquet.ID, Name: "李小美", Password: "4821"}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatal("expected duplicate password within a gathering to be rejected")
	}

	// The same code under a different gathering identifies a different
	// guest and is fine.
	other := Guest{GatheringID: reunion.ID, Name: "陳大同", Password: "4821"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create guest with same password in other gathering: %v", err)
	}

	// Names, by contrast, may repeat within a gathering.
	namesake := Guest{GatheringID: banquet.ID, Name: "王小明", Password: "7777"}
	if err := db.Create(&namesake).Error; err != nil {
		t.Fatalf("create guest sharing a name: %v", err)
	}
}

func TestGuestRequiresExistingGathering(t *testing.T) {
	db := testDB(t)

	guest := Guest{GatheringID: uuid.New(), Name: "幽靈賓客", Password: "0000"}
	if err := db.Create(&guest).Error; err == nil {
		t.Fatal("expected guest with unknown gathering to be rejected by the foreign key")
	}
}

func TestDeleteGatheringCascadesGuests(t *testing.T) {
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
	for _, guest := range []Guest{
		{GatheringID: doomed.ID, Name: "王小明", Password: "1111"},
		{GatheringID: doomed.ID, Name: "李小美", Password: "2222"},
		{GatheringID: keep.ID, Name: "陳大同", Password: "1111"},
	} {
		if err := db.Create(&guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}

	if err := db.Delete(&doomed).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&Guest{}).Where("gathering_id = ?", doomed.ID).Count(&count).Error; err != nil {
		t.Fatalf("count deleted gathering's guests: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned guests after gathering delete = %d, want 0", count)
	}
	if err := db.Model(&Guest{}).Where("gathering_id = ?", keep.ID).Count(&count).Error; err != nil {
		t.Fatalf("count kept gathering's guests: %v", err)
	}
	if count != 1 {
		t.Errorf("kept gathering's guests = %d, want 1", count)
	}
}
