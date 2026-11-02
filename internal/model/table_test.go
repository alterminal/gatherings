package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestCreateTable(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "owner@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	tbl := Table{
		GatheringID: g.ID,
		Name:        "主桌",
		Seats:       12,
		Position:    1,
	}
	if err := db.Create(&tbl).Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if tbl.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	var got Table
	if err := db.First(&got, tbl.ID).Error; err != nil {
		t.Fatalf("reload table: %v", err)
	}
	if got.GatheringID != g.ID {
		t.Errorf("GatheringID = %v, want %v", got.GatheringID, g.ID)
	}
	if got.Name != "主桌" {
		t.Errorf("Name = %q, want %q", got.Name, "主桌")
	}
	if got.Seats != 12 {
		t.Errorf("Seats = %d, want 12", got.Seats)
	}
	if got.Position != 1 {
		t.Errorf("Position = %d, want 1", got.Position)
	}
}

func TestTablesSortedByPosition(t *testing.T) {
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

	// Insert out of order and interleave the other gathering's table to
	// check both the sort and the per-gathering isolation.
	for _, tbl := range []Table{
		{GatheringID: banquet.ID, Name: "第三桌", Seats: 10, Position: 3},
		{GatheringID: banquet.ID, Name: "主桌", Seats: 12, Position: 1},
		{GatheringID: other.ID, Name: "別場的桌", Seats: 8, Position: 0},
		{GatheringID: banquet.ID, Name: "第二桌", Seats: 10, Position: 2},
	} {
		if err := db.Create(&tbl).Error; err != nil {
			t.Fatalf("create table %q: %v", tbl.Name, err)
		}
	}

	var got []Table
	err := db.Where("gathering_id = ?", banquet.ID).
		Order("position ASC, created_at ASC").
		Find(&got).Error
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	want := []string{"主桌", "第二桌", "第三桌"}
	if len(got) != len(want) {
		t.Fatalf("got %d tables, want %d", len(got), len(want))
	}
	for i, name := range want {
		if got[i].Name != name {
			t.Errorf("table %d = %q, want %q", i, got[i].Name, name)
		}
	}
}

func TestTableRequiresExistingGathering(t *testing.T) {
	db := testDB(t)

	tbl := Table{GatheringID: uuid.New(), Name: "幽靈桌", Seats: 10, Position: 1}
	if err := db.Create(&tbl).Error; err == nil {
		t.Fatal("expected table with unknown gathering to be rejected by the foreign key")
	}
}

func TestDeleteGatheringCascadesTables(t *testing.T) {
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
	for _, tbl := range []Table{
		{GatheringID: doomed.ID, Name: "主桌", Seats: 12, Position: 1},
		{GatheringID: doomed.ID, Name: "第二桌", Seats: 10, Position: 2},
		{GatheringID: keep.ID, Name: "保留桌", Seats: 10, Position: 1},
	} {
		if err := db.Create(&tbl).Error; err != nil {
			t.Fatalf("create table %q: %v", tbl.Name, err)
		}
	}

	if err := db.Delete(&doomed).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&Table{}).Where("gathering_id = ?", doomed.ID).Count(&count).Error; err != nil {
		t.Fatalf("count deleted gathering's tables: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned tables after gathering delete = %d, want 0", count)
	}
	if err := db.Model(&Table{}).Where("gathering_id = ?", keep.ID).Count(&count).Error; err != nil {
		t.Fatalf("count kept gathering's tables: %v", err)
	}
	if count != 1 {
		t.Errorf("kept gathering's tables = %d, want 1", count)
	}
}
