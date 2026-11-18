package model

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestCreateGuestGroup(t *testing.T) {
	db := testDB(t)

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}

	group := GuestGroup{GatheringID: g.ID, Name: "新郎親友"}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("create guest group: %v", err)
	}
	if group.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	var got GuestGroup
	if err := db.First(&got, group.ID).Error; err != nil {
		t.Fatalf("reload guest group: %v", err)
	}
	if got.GatheringID != g.ID {
		t.Errorf("GatheringID = %v, want %v", got.GatheringID, g.ID)
	}
	if got.Name != "新郎親友" {
		t.Errorf("Name = %q, want %q", got.Name, "新郎親友")
	}
}

func TestDuplicateGuestGroupNameRejectedWithinGathering(t *testing.T) {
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

	if err := db.Create(&GuestGroup{GatheringID: banquet.ID, Name: "同事"}).Error; err != nil {
		t.Fatalf("create first group: %v", err)
	}
	if err := db.Create(&GuestGroup{GatheringID: banquet.ID, Name: "同事"}).Error; err == nil {
		t.Fatal("expected duplicate group name within a gathering to be rejected")
	}

	// The same name under a different gathering is a different group.
	if err := db.Create(&GuestGroup{GatheringID: reunion.ID, Name: "同事"}).Error; err != nil {
		t.Fatalf("create group with same name in other gathering: %v", err)
	}
}

func TestGuestGroupRequiresExistingGathering(t *testing.T) {
	db := testDB(t)

	group := GuestGroup{GatheringID: uuid.New(), Name: "幽靈群組"}
	if err := db.Create(&group).Error; err == nil {
		t.Fatal("expected guest group with unknown gathering to be rejected by the foreign key")
	}
}

// groupFixture is one gathering with two groups and two guests, the
// smallest roster on which many-to-many membership is visible.
type groupFixture struct {
	gathering        Gathering
	groomSide, peers GuestGroup
	ming, mei        Guest
}

func newGroupFixture(t *testing.T, db *gorm.DB) groupFixture {
	t.Helper()

	owner := Account{Email: "host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	f := groupFixture{gathering: Gathering{OwnerID: owner.ID, Name: "婚宴"}}
	if err := db.Create(&f.gathering).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	f.groomSide = GuestGroup{GatheringID: f.gathering.ID, Name: "新郎親友"}
	f.peers = GuestGroup{GatheringID: f.gathering.ID, Name: "大學同學"}
	for _, group := range []*GuestGroup{&f.groomSide, &f.peers} {
		if err := db.Create(group).Error; err != nil {
			t.Fatalf("create group %q: %v", group.Name, err)
		}
	}
	f.ming = Guest{GatheringID: f.gathering.ID, Name: "王小明", Account: "WANG01", Password: "1111"}
	f.mei = Guest{GatheringID: f.gathering.ID, Name: "李小美", Account: "LEE02", Password: "2222"}
	for _, guest := range []*Guest{&f.ming, &f.mei} {
		if err := db.Create(guest).Error; err != nil {
			t.Fatalf("create guest %q: %v", guest.Name, err)
		}
	}
	return f
}

func TestGuestGroupMembershipIsManyToMany(t *testing.T) {
	db := testDB(t)
	f := newGroupFixture(t, db)

	// 王小明 is in both groups; 大學同學 holds both guests.
	for _, m := range []GuestGroupMember{
		{GroupID: f.groomSide.ID, GuestID: f.ming.ID},
		{GroupID: f.peers.ID, GuestID: f.ming.ID},
		{GroupID: f.peers.ID, GuestID: f.mei.ID},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatalf("create membership: %v", err)
		}
	}

	var groups []GuestGroup
	err := db.Joins("JOIN gathering_guest_group_members m ON m.group_id = gathering_guest_groups.id").
		Where("m.guest_id = ?", f.ming.ID).
		Order("gathering_guest_groups.name").
		Find(&groups).Error
	if err != nil {
		t.Fatalf("list guest's groups: %v", err)
	}
	if len(groups) != 2 {
		t.Errorf("王小明 is in %d groups, want 2", len(groups))
	}

	var members []Guest
	err = db.Joins("JOIN gathering_guest_group_members m ON m.guest_id = gathering_guests.id").
		Where("m.group_id = ?", f.peers.ID).
		Find(&members).Error
	if err != nil {
		t.Fatalf("list group's members: %v", err)
	}
	if len(members) != 2 {
		t.Errorf("大學同學 has %d members, want 2", len(members))
	}
}

func TestDuplicateGuestGroupMembershipRejected(t *testing.T) {
	db := testDB(t)
	f := newGroupFixture(t, db)

	if err := db.Create(&GuestGroupMember{GroupID: f.peers.ID, GuestID: f.ming.ID}).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	if err := db.Create(&GuestGroupMember{GroupID: f.peers.ID, GuestID: f.ming.ID}).Error; err == nil {
		t.Fatal("expected the same guest joining the same group twice to be rejected")
	}
}

func TestGuestGroupMemberRequiresExistingGroupAndGuest(t *testing.T) {
	db := testDB(t)
	f := newGroupFixture(t, db)

	if err := db.Create(&GuestGroupMember{GroupID: uuid.New(), GuestID: f.ming.ID}).Error; err == nil {
		t.Error("expected membership in an unknown group to be rejected by the foreign key")
	}
	if err := db.Create(&GuestGroupMember{GroupID: f.peers.ID, GuestID: uuid.New()}).Error; err == nil {
		t.Error("expected membership of an unknown guest to be rejected by the foreign key")
	}
}

func TestDeleteGuestGroupKeepsGuests(t *testing.T) {
	db := testDB(t)
	f := newGroupFixture(t, db)

	for _, m := range []GuestGroupMember{
		{GroupID: f.groomSide.ID, GuestID: f.ming.ID},
		{GroupID: f.peers.ID, GuestID: f.ming.ID},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatalf("create membership: %v", err)
		}
	}

	// Deleting a group drops its memberships but not its guests, and
	// leaves the guests' other memberships alone.
	if err := db.Delete(&GuestGroup{}, f.groomSide.ID).Error; err != nil {
		t.Fatalf("delete guest group: %v", err)
	}

	if err := db.First(&Guest{}, f.ming.ID).Error; err != nil {
		t.Fatalf("guest disappeared with its group: %v", err)
	}
	var count int64
	if err := db.Model(&GuestGroupMember{}).Where("group_id = ?", f.groomSide.ID).Count(&count).Error; err != nil {
		t.Fatalf("count deleted group's memberships: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned memberships after group delete = %d, want 0", count)
	}
	if err := db.Model(&GuestGroupMember{}).Where("guest_id = ?", f.ming.ID).Count(&count).Error; err != nil {
		t.Fatalf("count guest's remaining memberships: %v", err)
	}
	if count != 1 {
		t.Errorf("guest's remaining memberships = %d, want 1", count)
	}
}

func TestDeleteGuestKeepsGuestGroups(t *testing.T) {
	db := testDB(t)
	f := newGroupFixture(t, db)

	for _, m := range []GuestGroupMember{
		{GroupID: f.peers.ID, GuestID: f.ming.ID},
		{GroupID: f.peers.ID, GuestID: f.mei.ID},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatalf("create membership: %v", err)
		}
	}

	// Deleting a guest drops their memberships but not the group, which
	// keeps its other members.
	if err := db.Delete(&Guest{}, f.ming.ID).Error; err != nil {
		t.Fatalf("delete guest: %v", err)
	}

	if err := db.First(&GuestGroup{}, f.peers.ID).Error; err != nil {
		t.Fatalf("group disappeared with its member: %v", err)
	}
	var count int64
	if err := db.Model(&GuestGroupMember{}).Where("group_id = ?", f.peers.ID).Count(&count).Error; err != nil {
		t.Fatalf("count group's remaining members: %v", err)
	}
	if count != 1 {
		t.Errorf("group's remaining members = %d, want 1", count)
	}
}

func TestDeleteGatheringCascadesGuestGroups(t *testing.T) {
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
	for _, group := range []GuestGroup{
		{GatheringID: doomed.ID, Name: "新郎親友"},
		{GatheringID: doomed.ID, Name: "新娘親友"},
		{GatheringID: keep.ID, Name: "新郎親友"},
	} {
		if err := db.Create(&group).Error; err != nil {
			t.Fatalf("create group %q: %v", group.Name, err)
		}
	}

	if err := db.Delete(&doomed).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&GuestGroup{}).Where("gathering_id = ?", doomed.ID).Count(&count).Error; err != nil {
		t.Fatalf("count deleted gathering's groups: %v", err)
	}
	if count != 0 {
		t.Errorf("orphaned groups after gathering delete = %d, want 0", count)
	}
	if err := db.Model(&GuestGroup{}).Where("gathering_id = ?", keep.ID).Count(&count).Error; err != nil {
		t.Fatalf("count kept gathering's groups: %v", err)
	}
	if count != 1 {
		t.Errorf("kept gathering's groups = %d, want 1", count)
	}
}
