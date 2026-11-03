package model

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// winnerFixture builds the chain a winner record hangs off: an owner, a
// gathering with a checked-in guest and a tier on stage.
func winnerFixture(t *testing.T, db *gorm.DB) (Gathering, Prize, Guest) {
	t.Helper()

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "尾牙"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	prize := Prize{GatheringID: g.ID, Name: "三獎：保溫杯", Quantity: 10, Position: 1, Status: PrizeDrawing}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	arrived := time.Now().Truncate(time.Microsecond)
	guest := Guest{GatheringID: g.ID, Name: "王小明", Account: "WANG01", Password: "AAAAAA", CheckinAt: &arrived}
	if err := db.Create(&guest).Error; err != nil {
		t.Fatalf("create guest: %v", err)
	}
	return g, prize, guest
}

func TestCreateWinner(t *testing.T) {
	db := testDB(t)
	g, prize, guest := winnerFixture(t, db)

	drawn := time.Now().Truncate(time.Microsecond)
	winner := Winner{
		GatheringID: g.ID,
		PrizeID:     prize.ID,
		GuestID:     &guest.ID,
		GuestName:   guest.Name,
		CreatedAt:   drawn,
	}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}
	if winner.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	var got Winner
	if err := db.First(&got, winner.ID).Error; err != nil {
		t.Fatalf("reload winner: %v", err)
	}
	if got.GatheringID != g.ID || got.PrizeID != prize.ID {
		t.Errorf("winner keys = (%v, %v), want (%v, %v)", got.GatheringID, got.PrizeID, g.ID, prize.ID)
	}
	if got.GuestID == nil || *got.GuestID != guest.ID {
		t.Errorf("GuestID = %v, want %v", got.GuestID, guest.ID)
	}
	if got.GuestName != "王小明" {
		t.Errorf("GuestName = %q, want 王小明", got.GuestName)
	}
	if !got.CreatedAt.Equal(drawn) {
		t.Errorf("CreatedAt = %v, want %v", got.CreatedAt, drawn)
	}
}

func TestWinnerOncePerGathering(t *testing.T) {
	db := testDB(t)
	g, prize, guest := winnerFixture(t, db)

	first := Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &guest.ID, GuestName: guest.Name}
	if err := db.Create(&first).Error; err != nil {
		t.Fatalf("create first win: %v", err)
	}
	// The same guest cannot win a second tier — or the same tier again —
	// in one gathering: one win per guest is the raffle's rule, so the
	// unique index rejects the row outright.
	again := Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &guest.ID, GuestName: guest.Name}
	if err := db.Create(&again).Error; err == nil {
		t.Fatal("expected the same guest's second win in one gathering to be rejected")
	}

	// A different guest of the same gathering may of course win too.
	arrived := time.Now().Truncate(time.Microsecond)
	other := Guest{GatheringID: g.ID, Name: "李小美", Account: "LEE02", Password: "BBBBBB", CheckinAt: &arrived}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create second guest: %v", err)
	}
	second := Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &other.ID, GuestName: other.Name}
	if err := db.Create(&second).Error; err != nil {
		t.Fatalf("create another guest's win: %v", err)
	}
}

func TestWinnerRequiresExistingPrize(t *testing.T) {
	db := testDB(t)
	g, _, guest := winnerFixture(t, db)

	ghost := Winner{GatheringID: g.ID, PrizeID: uuid.New(), GuestID: &guest.ID, GuestName: guest.Name}
	if err := db.Create(&ghost).Error; err == nil {
		t.Fatal("expected winner with unknown prize to be rejected by the foreign key")
	}
}

func TestDeleteGuestKeepsWinnerRecord(t *testing.T) {
	db := testDB(t)
	g, _, guest := winnerFixture(t, db)

	prize := Prize{GatheringID: g.ID, Name: "頭獎", Quantity: 1, Position: 1}
	if err := db.Create(&prize).Error; err != nil {
		t.Fatalf("create prize: %v", err)
	}
	winner := Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &guest.ID, GuestName: guest.Name}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}

	// Roster edits must not erase the draw history: deleting the guest
	// severs the link but keeps the line — the name was written at draw
	// time precisely for this.
	if err := db.Delete(&Guest{}, guest.ID).Error; err != nil {
		t.Fatalf("delete guest: %v", err)
	}
	var got Winner
	if err := db.First(&got, winner.ID).Error; err != nil {
		t.Fatalf("reload winner after guest delete: %v", err)
	}
	if got.GuestID != nil {
		t.Errorf("GuestID = %v, want nil after the guest was deleted", got.GuestID)
	}
	if got.GuestName != "王小明" {
		t.Errorf("GuestName = %q, want the name recorded at draw time", got.GuestName)
	}
}

func TestDeletePrizeCascadesWinners(t *testing.T) {
	db := testDB(t)
	g, prize, guest := winnerFixture(t, db)

	winner := Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &guest.ID, GuestName: guest.Name}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}
	if err := db.Delete(&Prize{}, prize.ID).Error; err != nil {
		t.Fatalf("delete prize: %v", err)
	}

	var count int64
	if err := db.Model(&Winner{}).Where("prize_id = ?", prize.ID).Count(&count).Error; err != nil {
		t.Fatalf("count orphaned winners: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned winners after prize delete = %d, want 0", count)
	}
}

func TestDeleteGatheringCascadesWinners(t *testing.T) {
	db := testDB(t)
	g, prize, guest := winnerFixture(t, db)

	winner := Winner{GatheringID: g.ID, PrizeID: prize.ID, GuestID: &guest.ID, GuestName: guest.Name}
	if err := db.Create(&winner).Error; err != nil {
		t.Fatalf("create winner: %v", err)
	}
	if err := db.Delete(&Gathering{}, g.ID).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&Winner{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count orphaned winners: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned winners after gathering delete = %d, want 0", count)
	}
}

func TestWinnersSortedByDrawTime(t *testing.T) {
	db := testDB(t)
	g, prize, _ := winnerFixture(t, db)

	arrived := time.Now().Truncate(time.Microsecond)
	names := []string{"周大仁", "李小美", "陳大同"}
	accounts := []string{"ZHOU01", "LEE02", "CHEN03"}
	passwords := []string{"DDDDDD", "BBBBBB", "CCCCCC"}
	base := arrived.Add(time.Minute)
	for i, name := range names {
		guest := Guest{GatheringID: g.ID, Name: name, Account: accounts[i], Password: passwords[i], CheckinAt: &arrived}
		if err := db.Create(&guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", name, err)
		}
		winner := Winner{
			GatheringID: g.ID,
			PrizeID:     prize.ID,
			GuestID:     &guest.ID,
			GuestName:   name,
			// Insert out of order: the winner list must come back in
			// the order the names were drawn, not row order.
			CreatedAt: base.Add(time.Duration(len(names)-i) * time.Second),
		}
		if err := db.Create(&winner).Error; err != nil {
			t.Fatalf("create winner %q: %v", name, err)
		}
	}

	var got []Winner
	err := db.Where("prize_id = ?", prize.ID).
		Order("created_at ASC, id ASC").
		Find(&got).Error
	if err != nil {
		t.Fatalf("list winners: %v", err)
	}
	// created_at is base+3s, base+2s, base+1s for 周大仁, 李小美, 陳大同,
	// so the draw order is the reverse of insertion.
	want := []string{"陳大同", "李小美", "周大仁"}
	if len(got) != len(want) {
		t.Fatalf("got %d winners, want %d", len(got), len(want))
	}
	for i, name := range want {
		if got[i].GuestName != name {
			t.Errorf("winner %d = %q, want %q", i, got[i].GuestName, name)
		}
	}
}
