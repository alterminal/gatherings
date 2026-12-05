package gatherings

// Tests for the gathering image page; they reuse the helpers from
// gatherings_test.go within the same package.

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

// pngBytes is the smallest prefix http.DetectContentType recognizes as
// PNG: the signature plus the start of the IHDR chunk. The page never
// decodes the bytes, only stores and serves them, so a prefix is enough.
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")

// postImageUpload builds a multipart POST to path with the purpose field
// and, when withFile, a file part. base supplies the session cookie.
func postImageUpload(t *testing.T, path, typ, filename string, data []byte, withFile bool, base *http.Request) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if typ != "" {
		if err := writer.WriteField("type", typ); err != nil {
			t.Fatalf("write type field: %v", err)
		}
	}
	if withFile {
		part, err := writer.CreateFormFile("file", filename)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatalf("write form file: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	r := httptest.NewRequest(http.MethodPost, path, &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	if base != nil {
		r.Header.Set("Cookie", base.Header.Get("Cookie"))
	}
	return r
}

// imagesBase is the image page path of one gathering.
func imagesBase(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/images"
}

// uploadImage posts one image through the handler, checks the redirect
// back to the page, and returns the newest stored image of the gathering.
func uploadImage(t *testing.T, db *gorm.DB, srv http.Handler, g model.Gathering, typ, filename string, data []byte, base *http.Request) model.GatheringImage {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, postImageUpload(t, imagesBase(g.ID), typ, filename, data, true, base))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != imagesBase(g.ID) {
		t.Fatalf("upload status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), imagesBase(g.ID))
	}
	var img model.GatheringImage
	if err := db.Where("gathering_id = ? AND type = ?", g.ID, typ).
		Order("created_at DESC").
		First(&img).Error; err != nil {
		t.Fatalf("load uploaded image: %v", err)
	}
	return img
}

// imageFixture seeds an account with one gathering to upload into.
func imageFixture(t *testing.T, db *gorm.DB) (model.Gathering, *http.Request) {
	t.Helper()
	owner, ownerReq := signIn(t, db, "owner@example.com")
	g := model.Gathering{OwnerID: owner.ID, Name: "婚宴"}
	if err := db.Create(&g).Error; err != nil {
		t.Fatalf("create gathering: %v", err)
	}
	return g, ownerReq
}

func TestImagesRequireSignIn(t *testing.T) {
	srv := newServer(t, testDB(t))
	base := imagesBase(uuid.New())

	for _, path := range []string{base, base + "/" + uuid.New().String()} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/landing" {
			t.Errorf("GET %s anonymous = %d %q, want 303 /landing", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestUploadImage(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	g, ownerReq := imageFixture(t, db)

	img := uploadImage(t, db, srv, g, string(model.GatheringImageCheckinBackground), "簽到背景.png", pngBytes, ownerReq)

	if img.Type != model.GatheringImageCheckinBackground {
		t.Errorf("Type = %q, want %q", img.Type, model.GatheringImageCheckinBackground)
	}
	if img.Position != 1 {
		t.Errorf("Position = %d, want 1 for the first image of a purpose", img.Position)
	}
	var file model.File
	if err := db.First(&file, "id = ?", img.FileID).Error; err != nil {
		t.Fatalf("load uploaded file: %v", err)
	}
	if file.Name != "簽到背景.png" {
		t.Errorf("Name = %q, want 簽到背景.png", file.Name)
	}
	// The stored type is the sniffed one, not whatever the multipart
	// part's headers claimed.
	if file.ContentType != "image/png" {
		t.Errorf("ContentType = %q, want image/png", file.ContentType)
	}
	if file.Size != int64(len(pngBytes)) {
		t.Errorf("Size = %d, want %d", file.Size, len(pngBytes))
	}
	if !bytes.Equal(file.Content, pngBytes) {
		t.Errorf("Content = %v, want the uploaded bytes", file.Content)
	}

	// The page lists the uploaded image with its thumbnails and a way to
	// delete it.
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(imagesBase(g.ID), ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("page status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"活動圖片", "婚宴", "共 1 張", "簽到頁背景", "簽到背景.png",
		`src="` + imagesBase(g.ID) + `/` + img.ID.String() + `"`,
		imagesBase(g.ID) + "/" + img.ID.String() + "/delete",
		"封面", "大屏背景",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("image page missing %q", want)
		}
	}
}

func TestUploadImageValidation(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	g, ownerReq := imageFixture(t, db)

	cases := []struct {
		name     string
		typ      string
		filename string
		data     []byte
		withFile bool
		error    string
	}{
		{
			name:     "unknown purpose",
			typ:      "poster",
			filename: "image.png",
			data:     pngBytes,
			withFile: true,
			error:    "請選擇圖片的用途",
		},
		{
			name:     "missing file part",
			typ:      string(model.GatheringImageCover),
			withFile: false,
			error:    "請選擇要上傳的圖片",
		},
		{
			name:     "empty file",
			typ:      string(model.GatheringImageCover),
			filename: "empty.png",
			withFile: true,
			error:    "上傳的檔案是空的",
		},
		{
			name:     "not an image",
			typ:      string(model.GatheringImageCover),
			filename: "notes.txt",
			data:     []byte("這不是圖片"),
			withFile: true,
			error:    "請上傳 PNG、JPEG、WebP 或 GIF",
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, postImageUpload(t, imagesBase(g.ID), tc.typ, tc.filename, tc.data, tc.withFile, ownerReq))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want 422", tc.name, rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, tc.error) {
			t.Errorf("%s: body missing error %q", tc.name, tc.error)
		}
	}

	var imgCount, fileCount int64
	if err := db.Model(&model.GatheringImage{}).Count(&imgCount).Error; err != nil {
		t.Fatalf("count images: %v", err)
	}
	if err := db.Model(&model.File{}).Count(&fileCount).Error; err != nil {
		t.Fatalf("count files: %v", err)
	}
	if imgCount != 0 || fileCount != 0 {
		t.Errorf("stored after invalid uploads = %d images, %d files; want 0, 0", imgCount, fileCount)
	}
}

func TestUploadImagePositionsAndCoverReplacement(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	g, ownerReq := imageFixture(t, db)

	// Backgrounds accumulate: each upload takes the next position of its
	// own purpose, independently of other purposes.
	first := uploadImage(t, db, srv, g, string(model.GatheringImageDrawBackground), "大屏一.png", pngBytes, ownerReq)
	second := uploadImage(t, db, srv, g, string(model.GatheringImageDrawBackground), "大屏二.png", pngBytes, ownerReq)
	if first.Position != 1 || second.Position != 2 {
		t.Errorf("background positions = %d, %d; want 1, 2", first.Position, second.Position)
	}
	cover := uploadImage(t, db, srv, g, string(model.GatheringImageCover), "封面.png", pngBytes, ownerReq)
	if cover.Position != 1 {
		t.Errorf("cover Position = %d, want 1", cover.Position)
	}

	// A second cover replaces the first, file included: an event has one
	// cover, and the replaced bytes must not linger unreferenced.
	replacement := uploadImage(t, db, srv, g, string(model.GatheringImageCover), "新封面.png", append(pngBytes, 0x00), ownerReq)
	if replacement.ID == cover.ID {
		t.Fatal("expected a new cover row after re-uploading")
	}
	var covers []model.GatheringImage
	if err := db.Where("gathering_id = ? AND type = ?", g.ID, model.GatheringImageCover).Find(&covers).Error; err != nil {
		t.Fatalf("load covers: %v", err)
	}
	if len(covers) != 1 {
		t.Errorf("covers after replacement = %d, want 1", len(covers))
	}
	if err := db.First(&model.File{}, "id = ?", cover.FileID).Error; err == nil {
		t.Error("replaced cover's file still exists, want it deleted")
	}
	var files int64
	if err := db.Model(&model.File{}).Count(&files).Error; err != nil {
		t.Fatalf("count files: %v", err)
	}
	// Two backgrounds plus the surviving cover.
	if files != 3 {
		t.Errorf("files = %d, want 3", files)
	}
}

func TestServeImage(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	g, ownerReq := imageFixture(t, db)
	img := uploadImage(t, db, srv, g, string(model.GatheringImageCover), "封面.png", pngBytes, ownerReq)
	url := imagesBase(g.ID) + "/" + img.ID.String()

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, get(url, ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", rec.Header().Get("X-Content-Type-Options"))
	}
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Error("served bytes differ from the uploaded content")
	}

	// Another account, another gathering's path and a malformed ID are
	// all plain 404s: the address alone never reveals the bytes.
	_, intruderReq := signIn(t, db, "intruder@example.com")
	other := model.Gathering{OwnerID: g.OwnerID, Name: "尾牙"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create second gathering: %v", err)
	}
	for _, r := range []*http.Request{
		get(url, intruderReq),
		get(imagesBase(other.ID)+"/"+img.ID.String(), ownerReq),
		get(imagesBase(g.ID)+"/not-a-uuid", ownerReq),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", r.URL.Path, rec.Code)
		}
	}
}

func TestDeleteImage(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	g, ownerReq := imageFixture(t, db)
	img := uploadImage(t, db, srv, g, string(model.GatheringImageDrawBackground), "大屏.png", pngBytes, ownerReq)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, imagesBase(g.ID)+"/"+img.ID.String()+"/delete", nil, ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != imagesBase(g.ID) {
		t.Fatalf("delete status = %d %q, want 303 %s", rec.Code, rec.Header().Get("Location"), imagesBase(g.ID))
	}

	var count int64
	if err := db.Model(&model.GatheringImage{}).Count(&count).Error; err != nil {
		t.Fatalf("count images: %v", err)
	}
	if count != 0 {
		t.Errorf("images after delete = %d, want 0", count)
	}
	// The file goes with the link, so the bytes are not left unreachable.
	if err := db.Model(&model.File{}).Count(&count).Error; err != nil {
		t.Fatalf("count files: %v", err)
	}
	if count != 0 {
		t.Errorf("files after delete = %d, want 0", count)
	}
}

func TestDeleteImageOwnershipEnforced(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	g, ownerReq := imageFixture(t, db)
	img := uploadImage(t, db, srv, g, string(model.GatheringImageCover), "封面.png", pngBytes, ownerReq)
	_, intruderReq := signIn(t, db, "intruder@example.com")
	base := imagesBase(g.ID)

	// A foreign account gets plain 404s on every image route: the page,
	// the bytes and the delete.
	for _, r := range []*http.Request{
		get(base, intruderReq),
		post(t, base, nil, intruderReq),
		get(base+"/"+img.ID.String(), intruderReq),
		post(t, base+"/"+img.ID.String()+"/delete", nil, intruderReq),
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status = %d, want 404", r.Method, r.URL.Path, rec.Code)
		}
	}

	var count int64
	if err := db.Model(&model.GatheringImage{}).Count(&count).Error; err != nil {
		t.Fatalf("count images: %v", err)
	}
	if count != 1 {
		t.Errorf("images after foreign access = %d, want 1", count)
	}
}

func TestDeleteGatheringRemovesImageFiles(t *testing.T) {
	db := testDB(t)
	srv := newServer(t, db)
	g, ownerReq := imageFixture(t, db)
	uploadImage(t, db, srv, g, string(model.GatheringImageCover), "封面.png", pngBytes, ownerReq)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, post(t, "/gatherings/"+g.ID.String()+"/delete", nil, ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete gathering status = %d, want 303", rec.Code)
	}

	// The gathering cascade covers the image links; the files behind
	// them are the handler's job, and leaving them would mean bytes no
	// row points at.
	for _, dest := range []any{&model.Gathering{}, &model.GatheringImage{}, &model.File{}} {
		var count int64
		if err := db.Model(dest).Count(&count).Error; err != nil {
			t.Fatalf("count %T: %v", dest, err)
		}
		if count != 0 {
			t.Errorf("%T rows after gathering delete = %d, want 0", dest, count)
		}
	}
}
