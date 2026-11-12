package gatherings

// This file serves the image page nested under one of the account's
// gatherings: uploading an image for a purpose (cover, check-in page
// background, big-screen background), listing what has been uploaded so
// far, streaming the bytes back for the page's thumbnails, and deleting
// an image together with the file behind it.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

const (
	// maxImageUploadBytes caps one uploaded image. Event photos and
	// backgrounds are a few hundred KiB to a few MiB, so 10 MiB leaves
	// room for a straight-from-camera JPEG while bounding what one
	// request may make the server buffer.
	maxImageUploadBytes = 10 << 20
)

// imageTypes are the purposes the upload form offers, in form order. The
// template's select and the page's groups both follow it, so the type the
// select default-selects (the first) always has a group below it.
var imageTypes = []model.GatheringImageType{
	model.GatheringImageCover,
	model.GatheringImageCheckinBackground,
	model.GatheringImageDrawBackground,
}

// imageContentTypes are the media types an upload may carry, as sniffed
// from the bytes rather than trusted from the browser: the sniffed value
// is what the file row stores and what the serving handler sends back.
// SVG is excluded on purpose — served inline it can run script.
var imageContentTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/webp": true,
	"image/gif":  true,
}

// registerImageRoutes mounts the image routes on mux. They nest under
// /gatherings/{id} and reuse the {id} segment name; the image's own
// segment is {imageID}.
func (h *Handler) registerImageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/images", h.listImages)
	mux.HandleFunc("POST /gatherings/{id}/images", h.uploadImage)
	mux.HandleFunc("GET /gatherings/{id}/images/{imageID}", h.serveImage)
	mux.HandleFunc("POST /gatherings/{id}/images/{imageID}/delete", h.deleteImage)
}

// listImages renders the uploading form and the gathering's images
// grouped by purpose.
func (h *Handler) listImages(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	view, ok := h.imagesView(w, r, acc, g)
	if !ok {
		return
	}
	h.render.Render(w, http.StatusOK, "images", view)
}

// uploadImage stores one uploaded image for the chosen purpose. The
// purpose decides whether the new image is added or replaces what is
// there: a gathering has one cover, so a new cover replaces the old one
// (and its file), while backgrounds accumulate in upload order.
func (h *Handler) uploadImage(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxImageUploadBytes)
	name, contentType, data, msg := readImageUpload(r)
	typ := model.GatheringImageType(strings.TrimSpace(r.FormValue("type")))
	if msg == "" && !validImageType(typ) {
		msg = "請選擇圖片的用途。"
	}
	if msg != "" {
		h.renderImageError(w, r, acc, g, typ, msg)
		return
	}
	if err := h.storeImage(r.Context(), g, typ, name, contentType, data); err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, imagesPath(g.ID), http.StatusSeeOther)
}

// serveImage streams an image's bytes back. The gathering ownership check
// is what decides who may read them: the bytes are only reachable through
// an image link of a gathering the account owns.
func (h *Handler) serveImage(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	img, ok := h.ownedImage(w, r, acc, g)
	if !ok {
		return
	}
	var file model.File
	err := h.db.WithContext(r.Context()).First(&file, "id = ?", img.FileID).Error
	switch {
	case err == nil:
	case errors.Is(err, gorm.ErrRecordNotFound):
		// The file behind the link is gone; the link itself is
		// unreachable content, so the request is a plain miss.
		http.NotFound(w, r)
		return
	default:
		h.serverError(w, r, acc)
		return
	}
	// The content type is the value sniffed at upload time, never the
	// browser's claim, and nosniff keeps the browser from second-guessing
	// it on the way back out.
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Thumbnails repeat on every page render and change only when the
	// image is replaced, so a short private cache keeps the page light
	// without outliving the host's session on a shared device.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(file.Content); err != nil {
		// The response has started; nothing to do but fail silently.
		_ = err
	}
}

// deleteImage removes one image and the file behind it. The link alone
// would leave the bytes in the database with nothing pointing at them,
// so both go in one transaction (deleting the file cascades the link).
func (h *Handler) deleteImage(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	img, ok := h.ownedImage(w, r, acc, g)
	if !ok {
		return
	}
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		return tx.Delete(&model.File{}, "id = ?", img.FileID).Error
	})
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, imagesPath(g.ID), http.StatusSeeOther)
}

// ownedImage loads the image addressed by the route, provided it belongs
// to the given gathering. A missing or foreign ID is a plain 404 so the
// response does not reveal whether the image exists.
func (h *Handler) ownedImage(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (*model.GatheringImage, bool) {
	id, err := uuid.Parse(r.PathValue("imageID"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var img model.GatheringImage
	err = h.db.WithContext(r.Context()).First(&img, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &img, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
}

// storeImage writes the file and its link in one transaction. A cover
// replaces the gathering's existing cover — an event has one — while
// backgrounds append, each taking the next position of its purpose.
func (h *Handler) storeImage(ctx context.Context, g *model.Gathering, typ model.GatheringImageType, name, contentType string, data []byte) error {
	return h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		position := 1
		if typ == model.GatheringImageCover {
			var old []model.GatheringImage
			if err := tx.Where("gathering_id = ? AND type = ?", g.ID, typ).Find(&old).Error; err != nil {
				return err
			}
			for _, img := range old {
				// Deleting the file cascades the link, so the replaced
				// cover's bytes go with it.
				if err := tx.Delete(&model.File{}, "id = ?", img.FileID).Error; err != nil {
					return err
				}
			}
		} else {
			var next int
			if err := tx.Model(&model.GatheringImage{}).
				Where("gathering_id = ? AND type = ?", g.ID, typ).
				Select("COALESCE(MAX(position), 0)").
				Scan(&next).Error; err != nil {
				return err
			}
			position = next + 1
		}

		file := model.File{
			Name:        name,
			ContentType: contentType,
			Size:        int64(len(data)),
			Content:     data,
		}
		if err := tx.Create(&file).Error; err != nil {
			return err
		}
		img := model.GatheringImage{
			GatheringID: g.ID,
			FileID:      file.ID,
			Type:        typ,
			Position:    position,
		}
		return tx.Create(&img).Error
	})
}

// imagesView builds the page's data: every purpose in form order with
// its images, each paired with the file's metadata for the tile. File
// bytes are not loaded — the thumbnails fetch them through their own
// URLs.
func (h *Handler) imagesView(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (web.GatheringImagesView, bool) {
	view := web.GatheringImagesView{
		Nav:       h.navGathering(acc, g, "images"),
		Gathering: *g,
		Action:    imagesPath(g.ID),
		Types:     imageTypes,
	}

	var imgs []model.GatheringImage
	if err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("type ASC, position ASC, created_at ASC").
		Find(&imgs).Error; err != nil {
		h.serverError(w, r, acc)
		return view, false
	}

	files := make(map[uuid.UUID]model.File, len(imgs))
	if len(imgs) > 0 {
		ids := make([]uuid.UUID, len(imgs))
		for i, img := range imgs {
			ids[i] = img.FileID
		}
		var stored []model.File
		if err := h.db.WithContext(r.Context()).
			Select("id", "name", "content_type", "size").
			Where("id IN ?", ids).
			Find(&stored).Error; err != nil {
			h.serverError(w, r, acc)
			return view, false
		}
		for _, f := range stored {
			files[f.ID] = f
		}
	}

	byType := make(map[model.GatheringImageType][]web.GatheringImageItem, len(imageTypes))
	for _, img := range imgs {
		file, ok := files[img.FileID]
		if !ok {
			continue // a file without a row renders nothing
		}
		url := imagesPath(g.ID) + "/" + img.ID.String()
		byType[img.Type] = append(byType[img.Type], web.GatheringImageItem{
			Image:        img,
			File:         file,
			URL:          url,
			DeleteAction: url + "/delete",
		})
		view.Count++
	}
	for _, typ := range imageTypes {
		view.Groups = append(view.Groups, web.GatheringImageGroup{Type: typ, Images: byType[typ]})
	}
	return view, true
}

// renderImageError re-renders the image page with a validation message
// above the form, keeping the chosen purpose selected.
func (h *Handler) renderImageError(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, typ model.GatheringImageType, msg string) {
	view, ok := h.imagesView(w, r, acc, g)
	if !ok {
		return
	}
	view.SelectedType = typ
	view.Error = msg
	h.render.Render(w, http.StatusUnprocessableEntity, "images", view)
}

// readImageUpload reads the upload's file part and validates it on its
// own, before any stored state is considered. It returns the file name,
// the sniffed content type and the bytes; msg holds the user-facing
// problem, empty when the upload may be stored.
func readImageUpload(r *http.Request) (name, contentType string, data []byte, msg string) {
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return "", "", nil, "圖片大小超過上限，請縮小後重試。"
		}
		return "", "", nil, "請選擇要上傳的圖片。"
	}
	defer file.Close()

	data, err = io.ReadAll(file)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return "", "", nil, "圖片大小超過上限，請縮小後重試。"
		}
		return "", "", nil, "無法讀取上傳的檔案，請重試。"
	}
	if len(data) == 0 {
		return "", "", nil, "上傳的檔案是空的，請重新選擇。"
	}
	contentType = http.DetectContentType(data)
	if !imageContentTypes[contentType] {
		return "", "", nil, "請上傳 PNG、JPEG、WebP 或 GIF 格式的圖片。"
	}

	// The browser may send a whole path; keep only the last segment, and
	// fall back to a name when nothing usable came through. Column size
	// is 255 characters, so a longer name is cut rather than rejected —
	// the name is a download label, not data.
	name = strings.TrimSpace(path.Base(header.Filename))
	if name == "" || name == "." || name == "/" {
		name = "image"
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		name = string([]rune(name)[:maxNameRunes])
	}
	return name, contentType, data, ""
}

// validImageType reports whether typ is one of the purposes the upload
// form offers; anything else is tampering or a stale form.
func validImageType(typ model.GatheringImageType) bool {
	for _, known := range imageTypes {
		if typ == known {
			return true
		}
	}
	return false
}

// backgroundImageURL is the URL of the image a page decorates itself
// with: the first image of the given purpose, or "" when the gathering
// has none — a page without an uploaded background keeps its plain
// styling. The first by (position, created_at) is the one the image page
// lists first, so the host's ordering decides.
func (h *Handler) backgroundImageURL(ctx context.Context, gatheringID uuid.UUID, typ model.GatheringImageType) (string, error) {
	var img model.GatheringImage
	err := h.db.WithContext(ctx).
		Where("gathering_id = ? AND type = ?", gatheringID, typ).
		Order("position ASC, created_at ASC").
		First(&img).Error
	switch {
	case err == nil:
		return imagesPath(gatheringID) + "/" + img.ID.String(), nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return "", nil
	default:
		return "", err
	}
}

// imagesPath is the image page of one gathering.
func imagesPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/images"
}
