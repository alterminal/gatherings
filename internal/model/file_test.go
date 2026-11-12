package model

import (
	"bytes"
	"testing"

	"github.com/google/uuid"
)

func TestCreateFile(t *testing.T) {
	db := testDB(t)

	// Bytes that are not valid UTF-8, as any real binary upload would be.
	content := []byte{0x50, 0x4b, 0x03, 0x04, 0x00, 0xff, 0x00, 0x01}
	f := File{
		Name:        "座位表.xlsx",
		ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		Size:        int64(len(content)),
		Content:     content,
	}
	if err := db.Create(&f).Error; err != nil {
		t.Fatalf("create file: %v", err)
	}
	if f.ID == uuid.Nil {
		t.Fatal("expected database-generated ID to be backfilled after create")
	}

	// Reload: the bytes must survive the round trip unchanged, since
	// nothing downstream can repair a corrupted attachment.
	var got File
	if err := db.First(&got, f.ID).Error; err != nil {
		t.Fatalf("reload file: %v", err)
	}
	if !bytes.Equal(got.Content, content) {
		t.Errorf("Content = %v, want %v", got.Content, content)
	}
	if got.Name != "座位表.xlsx" {
		t.Errorf("Name = %q, want 座位表.xlsx", got.Name)
	}
	if got.Size != int64(len(content)) {
		t.Errorf("Size = %d, want %d", got.Size, len(content))
	}
	if got.ContentType != f.ContentType {
		t.Errorf("ContentType = %q, want %q", got.ContentType, f.ContentType)
	}
}

func TestFileSizeMustMatchContent(t *testing.T) {
	db := testDB(t)

	content := []byte("hello")
	for _, size := range []int64{0, 4, 6} {
		f := File{
			Name:        "mismatch.txt",
			ContentType: "text/plain",
			Size:        size,
			Content:     content,
		}
		if err := db.Create(&f).Error; err == nil {
			t.Errorf("expected file with Size %d but %d bytes of content to be rejected", size, len(content))
		}
	}
}

func TestEmptyFileRejected(t *testing.T) {
	db := testDB(t)

	// An attachment with no bytes says nothing; the check constraint
	// rejects it even though the metadata looks complete.
	f := File{
		Name:        "empty.txt",
		ContentType: "text/plain",
		Size:        0,
		Content:     []byte{},
	}
	if err := db.Create(&f).Error; err == nil {
		t.Fatal("expected empty file to be rejected")
	}
}

func TestFileMetadataQuerySkipsContent(t *testing.T) {
	db := testDB(t)

	content := []byte("listing payload")
	f := File{
		Name:        "listing.txt",
		ContentType: "text/plain",
		Size:        int64(len(content)),
		Content:     content,
	}
	if err := db.Create(&f).Error; err != nil {
		t.Fatalf("create file: %v", err)
	}

	// Listings read metadata only: selecting the columns explicitly must
	// leave Content unloaded instead of pulling every blob along.
	var got File
	if err := db.Select("id", "name", "size", "content_type").First(&got, f.ID).Error; err != nil {
		t.Fatalf("select file metadata: %v", err)
	}
	if got.Name != "listing.txt" || got.Size != int64(len(content)) {
		t.Errorf("metadata = (%q, %d), want (listing.txt, %d)", got.Name, got.Size, len(content))
	}
	if got.Content != nil {
		t.Errorf("Content = %v, want nil when not selected", got.Content)
	}
}

func TestFilesMayShareName(t *testing.T) {
	db := testDB(t)

	// Name is a download label, not a key: the same upload name twice is
	// two distinct files with distinct IDs.
	first := File{Name: "同名.txt", ContentType: "text/plain", Size: 1, Content: []byte("a")}
	if err := db.Create(&first).Error; err != nil {
		t.Fatalf("create first file: %v", err)
	}
	second := File{Name: "同名.txt", ContentType: "text/plain", Size: 1, Content: []byte("b")}
	if err := db.Create(&second).Error; err != nil {
		t.Fatalf("create second file with the same name: %v", err)
	}
	if first.ID == second.ID {
		t.Error("expected two rows for two files sharing a name")
	}
}
