package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestCreateCheckinKey(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	key := CheckinKey{GatheringID: g.ID, Key: "8XQ2M7KT"}
	if err := db.Create(&key).Error; err != nil {
		t.Fatalf("create check-in key: %v", err)
	}
	if key.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	// The door lookup path: a scan presenting only the key must resolve
	// to exactly one gathering, whose guests then identify themselves by
	// their credentials.
	var got CheckinKey
	if err := db.Where("key = ?", "8XQ2M7KT").First(&got).Error; err != nil {
		t.Fatalf("find key by value: %v", err)
	}
	if got.GatheringID != g.ID {
		t.Errorf("GatheringID = %v, want %v", got.GatheringID, g.ID)
	}
	if got.Key != "8XQ2M7KT" {
		t.Errorf("Key = %q, want %q", got.Key, "8XQ2M7KT")
	}
}

func TestDuplicateCheckinKeyRejected(t *testing.T) {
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
	if err := db.Create(&CheckinKey{GatheringID: banquet.ID, Key: "8XQ2M7KT"}).Error; err != nil {
		t.Fatalf("create banquet key: %v", err)
	}

	// Keys are unique across gatherings: a scanned key opens exactly one
	// event's door without the URL also naming the gathering.
	if err := db.Create(&CheckinKey{GatheringID: reunion.ID, Key: "8XQ2M7KT"}).Error; err == nil {
		t.Fatal("expected duplicate key across gatherings to be rejected")
	}
}

func TestSecondCheckinKeyForGatheringRejected(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	if err := db.Create(&CheckinKey{GatheringID: g.ID, Key: "8XQ2M7KT"}).Error; err != nil {
		t.Fatalf("create first key: %v", err)
	}

	// One gathering has one key; issuing a new one is an update of this
	// row, never a second row with a different value.
	second := CheckinKey{GatheringID: g.ID, Key: "P4N9R6DY"}
	if err := db.Create(&second).Error; err == nil {
		t.Fatal("expected a second key for the same gathering to be rejected")
	}
}

func TestCheckinKeyRequiresExistingGathering(t *testing.T) {
	db := testDB(t)

	key := CheckinKey{GatheringID: uuid.New(), Key: "8XQ2M7KT"}
	if err := db.Create(&key).Error; err == nil {
		t.Fatal("expected key with unknown gathering to be rejected by the foreign key")
	}
}

func TestDeleteGatheringCascadesCheckinKeys(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	doomed := Gathering{OwnerID: owner.ID, Name: "將取消的活動"}
	if err := db.Create(&doomed).Error; err != nil {
		t.Fatalf("create doomed gathering: %v", err)
	}
	kept := Gathering{OwnerID: owner.ID, Name: "留下的活動"}
	if err := db.Create(&kept).Error; err != nil {
		t.Fatalf("create kept gathering: %v", err)
	}
	for _, key := range []CheckinKey{
		{GatheringID: doomed.ID, Key: "8XQ2M7KT"},
		{GatheringID: kept.ID, Key: "P4N9R6DY"},
	} {
		if err := db.Create(&key).Error; err != nil {
			t.Fatalf("create key %q: %v", key.Key, err)
		}
	}

	if err := db.Delete(&Gathering{}, doomed.ID).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&CheckinKey{}).Where("gathering_id = ?", doomed.ID).Count(&count).Error; err != nil {
		t.Fatalf("count deleted gathering's keys: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned keys after gathering delete = %d, want 0", count)
	}
	if err := db.Model(&CheckinKey{}).Where("gathering_id = ?", kept.ID).Count(&count).Error; err != nil {
		t.Fatalf("count kept gathering's keys: %v", err)
	}
	if count != 1 {
		t.Errorf("kept gathering's keys = %d, want 1", count)
	}
}
