package model

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// imageFixture creates the rows every gathering image test needs: an
// owner, one of their gatherings, and one stored PNG to point at.
func imageFixture(t *testing.T, db *gorm.DB) (Gathering, File) {
	t.Helper()

	owner := Account{Email: "image-host@example.com"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	g := Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	content := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0xff}
	f := File{
		Name:        "cover.png",
		ContentType: "image/png",
		Size:        int64(len(content)),
		Content:     content,
	}
	if err := db.Create(&f).Error; err != nil {
		t.Fatalf("create file: %v", err)
	}
	return g, f
}

func TestCreateGatheringImage(t *testing.T) {
	db := testDB(t)

	g, f := imageFixture(t, db)

	img := GatheringImage{
		GatheringID: g.ID,
		FileID:      f.ID,
		Type:        GatheringImageCover,
		Position:    1,
	}
	if err := db.Create(&img).Error; err != nil {
		t.Fatalf("create gathering image: %v", err)
	}
	if img.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	var got GatheringImage
	if err := db.First(&got, img.ID).Error; err != nil {
		t.Fatalf("reload gathering image: %v", err)
	}
	if got.GatheringID != g.ID {
		t.Errorf("GatheringID = %v, want %v", got.GatheringID, g.ID)
	}
	if got.FileID != f.ID {
		t.Errorf("FileID = %v, want %v", got.FileID, f.ID)
	}
	if got.Type != GatheringImageCover {
		t.Errorf("Type = %q, want %q", got.Type, GatheringImageCover)
	}
	if got.Position != 1 {
		t.Errorf("Position = %d, want 1", got.Position)
	}
}

func TestGatheringImageRequiresType(t *testing.T) {
	db := testDB(t)

	g, f := imageFixture(t, db)

	// An image nobody can say the purpose of is never shown by any
	// page, so the check constraint rejects it even though the
	// not-null column alone would accept an empty string.
	img := GatheringImage{GatheringID: g.ID, FileID: f.ID}
	if err := db.Create(&img).Error; err == nil {
		t.Fatal("expected gathering image without a type to be rejected")
	}
}

func TestGatheringImageTypeIsStored(t *testing.T) {
	db := testDB(t)

	g, f := imageFixture(t, db)

	// Several purposes coexist in one gathering; the type is what tells
	// them apart on read.
	for _, typ := range []GatheringImageType{
		GatheringImageCover,
		GatheringImageCheckinBackground,
		GatheringImageDrawBackground,
	} {
		img := GatheringImage{GatheringID: g.ID, FileID: f.ID, Type: typ}
		if err := db.Create(&img).Error; err != nil {
			t.Fatalf("create %q image: %v", typ, err)
		}
	}

	var covers []GatheringImage
	if err := db.Where("gathering_id = ? AND type = ?", g.ID, GatheringImageCover).Find(&covers).Error; err != nil {
		t.Fatalf("query cover images: %v", err)
	}
	if len(covers) != 1 {
		t.Fatalf("cover images = %d, want 1", len(covers))
	}
	if covers[0].Type != GatheringImageCover {
		t.Errorf("Type = %q, want %q", covers[0].Type, GatheringImageCover)
	}
}

func TestDeleteGatheringCascadesImages(t *testing.T) {
	db := testDB(t)

	g, f := imageFixture(t, db)
	img := GatheringImage{GatheringID: g.ID, FileID: f.ID, Type: GatheringImageDrawBackground}
	if err := db.Create(&img).Error; err != nil {
		t.Fatalf("create gathering image: %v", err)
	}

	if err := db.Delete(&Gathering{}, g.ID).Error; err != nil {
		t.Fatalf("delete gathering: %v", err)
	}

	var count int64
	if err := db.Model(&GatheringImage{}).Where("gathering_id = ?", g.ID).Count(&count).Error; err != nil {
		t.Fatalf("count images: %v", err)
	}
	if count != 0 {
		t.Errorf("images left after gathering delete = %d, want 0", count)
	}

	// The cascade stops at the link: the file row survives on purpose,
	// so the deleting handler must remove it itself in the same
	// transaction to avoid unreachable bytes.
	var orphan File
	if err := db.First(&orphan, f.ID).Error; err != nil {
		t.Fatalf("expected file row to survive the gathering delete: %v", err)
	}
}

func TestDeleteFileCascadesImage(t *testing.T) {
	db := testDB(t)

	g, f := imageFixture(t, db)
	img := GatheringImage{GatheringID: g.ID, FileID: f.ID, Type: GatheringImageCheckinBackground}
	if err := db.Create(&img).Error; err != nil {
		t.Fatalf("create gathering image: %v", err)
	}

	// Deleting the file (the documented cleanup path) takes its link
	// with it, so no image row is left pointing at missing bytes.
	if err := db.Delete(&File{}, f.ID).Error; err != nil {
		t.Fatalf("delete file: %v", err)
	}

	var count int64
	if err := db.Model(&GatheringImage{}).Where("id = ?", img.ID).Count(&count).Error; err != nil {
		t.Fatalf("count images: %v", err)
	}
	if count != 0 {
		t.Errorf("images left after file delete = %d, want 0", count)
	}
}

func TestGatheringImageTypeLabel(t *testing.T) {
	cases := []struct {
		typ  GatheringImageType
		want string
	}{
		{GatheringImageCover, "封面"},
		{GatheringImageCheckinBackground, "簽到頁背景"},
		{GatheringImageDrawBackground, "大屏背景"},
		{GatheringImageType("unknown"), "unknown"},
	}
	for _, c := range cases {
		if got := c.typ.Label(); got != c.want {
			t.Errorf("Label(%q) = %q, want %q", c.typ, got, c.want)
		}
	}
}
