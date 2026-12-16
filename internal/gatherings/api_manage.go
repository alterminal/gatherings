package gatherings

// JSON API for the gathering management pages migrated to the React front
// end after the first batch: activity images (活動圖片) and tables (桌次
// 管理), including the single and batch table forms.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

// apiPageGathering identifies the gathering a management page belongs to,
// so the page can show its name and scope the sidebar.
type apiPageGathering struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func pageGathering(g *model.Gathering) apiPageGathering {
	return apiPageGathering{ID: g.ID.String(), Name: g.Name}
}

// registerManageAPIRoutes mounts the image and table JSON routes.
func (h *Handler) registerManageAPIRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gatherings/{id}/images", h.apiListImages)
	mux.HandleFunc("POST /api/gatherings/{id}/images", h.apiUploadImage)
	mux.HandleFunc("DELETE /api/gatherings/{id}/images/{imageID}", h.apiDeleteImage)

	mux.HandleFunc("GET /api/gatherings/{id}/tables", h.apiListTables)
	mux.HandleFunc("POST /api/gatherings/{id}/tables", h.apiCreateTable)
	mux.HandleFunc("POST /api/gatherings/{id}/tables/batch", h.apiCreateTables)
	mux.HandleFunc("GET /api/gatherings/{id}/tables/{tid}", h.apiGetTable)
	mux.HandleFunc("PUT /api/gatherings/{id}/tables/{tid}", h.apiUpdateTable)
	mux.HandleFunc("DELETE /api/gatherings/{id}/tables/{tid}", h.apiDeleteTable)
}

// apiImageItem is one uploaded image with the file metadata the tile shows.
type apiImageItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	URL         string `json:"url"`
}

type apiImageGroup struct {
	Type   string         `json:"type"`
	Label  string         `json:"label"`
	Images []apiImageItem `json:"images"`
}

type apiImagesResponse struct {
	Gathering apiPageGathering `json:"gathering"`
	Count     int              `json:"count"`
	Groups    []apiImageGroup  `json:"groups"`
}

// apiListImages returns the gathering's images grouped by purpose, in the
// same order the upload form offers the purposes.
func (h *Handler) apiListImages(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	resp, err := h.loadImages(r, g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) loadImages(r *http.Request, g *model.Gathering) (apiImagesResponse, error) {
	resp := apiImagesResponse{
		Gathering: pageGathering(g),
		Groups:    make([]apiImageGroup, 0, len(imageTypes)),
	}
	var imgs []model.GatheringImage
	if err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("type ASC, position ASC, created_at ASC").
		Find(&imgs).Error; err != nil {
		return resp, err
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
			return resp, err
		}
		for _, f := range stored {
			files[f.ID] = f
		}
	}
	byType := make(map[model.GatheringImageType][]apiImageItem, len(imageTypes))
	for _, img := range imgs {
		file, ok := files[img.FileID]
		if !ok {
			continue // a file without a row renders nothing
		}
		byType[img.Type] = append(byType[img.Type], apiImageItem{
			ID:          img.ID.String(),
			Name:        file.Name,
			ContentType: file.ContentType,
			Size:        file.Size,
			URL:         imagesPath(g.ID) + "/" + img.ID.String(),
		})
		resp.Count++
	}
	for _, typ := range imageTypes {
		items := byType[typ]
		if items == nil {
			items = []apiImageItem{}
		}
		resp.Groups = append(resp.Groups, apiImageGroup{
			Type:   string(typ),
			Label:  typ.Label(),
			Images: items,
		})
	}
	return resp, nil
}

// apiUploadImage stores one uploaded image for the chosen purpose.
func (h *Handler) apiUploadImage(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxImageUploadBytes)
	name, contentType, data, msg := readImageUpload(r)
	typ := model.GatheringImageType(strings.TrimSpace(r.FormValue("type")))
	if msg == "" && !validImageType(typ) {
		msg = "請選擇圖片的用途。"
	}
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	if err := h.storeImage(r.Context(), g, typ, name, contentType, data); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiDeleteImage removes one image and the file behind it.
func (h *Handler) apiDeleteImage(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	img, ok := h.apiOwnedImage(w, r, g)
	if !ok {
		return
	}
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		return tx.Delete(&model.File{}, "id = ?", img.FileID).Error
	})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiOwnedImage loads the image addressed by the route, provided it
// belongs to the gathering, answering 404 JSON otherwise.
func (h *Handler) apiOwnedImage(w http.ResponseWriter, r *http.Request, g *model.Gathering) (*model.GatheringImage, bool) {
	id, err := uuid.Parse(r.PathValue("imageID"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到圖片。")
		return nil, false
	}
	var img model.GatheringImage
	err = h.db.WithContext(r.Context()).First(&img, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &img, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到圖片。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil, false
}

// apiTable is one table row the table management pages show and edit.
type apiTable struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Seats    int    `json:"seats"`
	Position int    `json:"position"`
}

func tablePayload(tbl *model.Table) apiTable {
	return apiTable{
		ID:       tbl.ID.String(),
		Name:     tbl.Name,
		Seats:    tbl.Seats,
		Position: tbl.Position,
	}
}

type apiTablesResponse struct {
	Gathering  apiPageGathering `json:"gathering"`
	Tables     []apiTable       `json:"tables"`
	TotalSeats int              `json:"totalSeats"`
}

// apiListTables returns the gathering's tables in seating order.
func (h *Handler) apiListTables(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	var tables []model.Table
	err := h.db.WithContext(r.Context()).
		Where("gathering_id = ?", g.ID).
		Order("position ASC, created_at ASC").
		Find(&tables).Error
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	resp := apiTablesResponse{Gathering: pageGathering(g), Tables: make([]apiTable, 0, len(tables))}
	for i := range tables {
		resp.Tables = append(resp.Tables, tablePayload(&tables[i]))
		resp.TotalSeats += tables[i].Seats
	}
	writeJSON(w, http.StatusOK, resp)
}

// apiCreateTable stores a table; a blank position appends it after the
// gathering's current last one.
func (h *Handler) apiCreateTable(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	f, msg := parseTableForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	position := f.position
	if position == nil {
		var maxPos int
		err := h.db.WithContext(r.Context()).Model(&model.Table{}).
			Where("gathering_id = ?", g.ID).
			Select("COALESCE(MAX(position), 0)").
			Scan(&maxPos).Error
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
			return
		}
		next := maxPos + 1
		position = &next
	}
	tbl := model.Table{
		GatheringID: g.ID,
		Name:        f.Name,
		Seats:       f.seats,
		Position:    *position,
	}
	if err := h.db.WithContext(r.Context()).Create(&tbl).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusCreated, tablePayload(&tbl))
}

// apiCreateTables stores a whole batch after the current last table.
func (h *Handler) apiCreateTables(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	f, msg := parseBatchTableForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	var maxPos int
	err := h.db.WithContext(r.Context()).Model(&model.Table{}).
		Where("gathering_id = ?", g.ID).
		Select("COALESCE(MAX(position), 0)").
		Scan(&maxPos).Error
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	tables := make([]model.Table, f.count)
	for i := range tables {
		tables[i] = model.Table{
			GatheringID: g.ID,
			Name:        batchTableName(f.Template, f.start+i),
			Seats:       f.seats,
			Position:    maxPos + 1 + i,
		}
	}
	if err := h.db.WithContext(r.Context()).Create(&tables).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int{"created": len(tables)})
}

// apiGetTable returns one owned table for the edit form.
func (h *Handler) apiGetTable(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	tbl, ok := h.apiOwnedTable(w, r, g)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, tablePayload(tbl))
}

// apiUpdateTable saves the edit form over an existing table; a blank
// position keeps the stored one.
func (h *Handler) apiUpdateTable(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	tbl, ok := h.apiOwnedTable(w, r, g)
	if !ok {
		return
	}
	f, msg := parseTableForm(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	tbl.Name = f.Name
	tbl.Seats = f.seats
	if f.position != nil {
		tbl.Position = *f.position
	}
	if err := h.db.WithContext(r.Context()).Save(tbl).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, tablePayload(tbl))
}

// apiDeleteTable removes one of the gathering's tables.
func (h *Handler) apiDeleteTable(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	tbl, ok := h.apiOwnedTable(w, r, g)
	if !ok {
		return
	}
	if err := h.db.WithContext(r.Context()).Delete(&model.Table{}, tbl.ID).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiOwnedTable loads the table addressed by the route, provided it
// belongs to the gathering, answering 404 JSON otherwise.
func (h *Handler) apiOwnedTable(w http.ResponseWriter, r *http.Request, g *model.Gathering) (*model.Table, bool) {
	id, err := uuid.Parse(r.PathValue("tid"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到桌次。")
		return nil, false
	}
	var tbl model.Table
	err = h.db.WithContext(r.Context()).First(&tbl, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &tbl, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到桌次。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil, false
}
