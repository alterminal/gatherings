package gatherings

// 提供活動資料的 JSON 匯出與匯入：把一場活動的設定、桌次、群組、
// 賓客與禮金簿打包成單一 JSON 檔；匯入時以該檔建立一場屬於自己的
// 新活動，不覆蓋任何既有資料。簽到狀態、獎項與抽獎結果不在匯出範圍。

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

const (
	// activityFormat 與 activityVersion 標示檔案種類與格式版本，匯入
	// 時據此拒絕不是本系統匯出的檔案，也替日後的格式演進留下餘地。
	activityFormat  = "gatherings/gathering"
	activityVersion = 1

	// maxActivityUploadBytes 限制單次上傳的 JSON 檔大小。上萬筆賓客
	// 的檔案也只有數 MB，16 MiB 留有充足餘裕又能界定單一請求的負擔。
	maxActivityUploadBytes = 16 << 20

	// 各類資料的上限，避免誤傳的檔案在一次請求中建立無上限的資料列。
	maxActivityTables = 1000
	maxActivityGroups = 1000
	maxActivityGuests = 10000
	maxActivityGifts  = 20000

	// maxActivityErrors 限制頁面上顯示的逐項錯誤數量，超出的部分以
	// 筆數帶過，讓整份檔案都壞掉時頁面仍然可讀。
	maxActivityErrors = 10
)

// activityFile 是活動匯出檔的完整結構。設定沿用活動表單的欄位；
// 桌次、群組、賓客、禮金各自成列，賓客以桌次名稱、群組名稱與禮金
// 以賓客帳號互相引用，讓檔案不帶資料庫的 UUID，換一台伺服器也能匯入。
type activityFile struct {
	Format      string            `json:"format"`
	Version     int               `json:"version"`
	ExportedAt  string            `json:"exported_at,omitempty"`
	Gathering   activityGathering `json:"gathering"`
	Tables      []activityTable   `json:"tables"`
	GuestGroups []activityGroup   `json:"guest_groups"`
	Guests      []activityGuest   `json:"guests"`
	Gifts       []activityGift    `json:"gifts"`
}

// activityGathering 是活動設定，對應編輯活動表單可改的欄位。時間以
// RFC 3339 字串表示，未設定時為 null；time_zone 是排程解讀用的 IANA
// 時區名稱，舊檔沒有這個欄位時沿用伺服器時區。
type activityGathering struct {
	Name                 string  `json:"name"`
	Description          *string `json:"description,omitempty"`
	TimeZone             string  `json:"time_zone,omitempty"`
	TextColor            string  `json:"text_color,omitempty"`
	FireworksScale       float64 `json:"fireworks_scale,omitempty"`
	FireworksSparks      int     `json:"fireworks_sparks,omitempty"`
	FireworksSparkScale  float64 `json:"fireworks_spark_scale,omitempty"`
	ScreenQRCode         bool    `json:"screen_qr_code,omitempty"`
	CheckinAccountLabel  string  `json:"checkin_account_label,omitempty"`
	CheckinPasswordLabel string  `json:"checkin_password_label,omitempty"`
	StartsAt             *string `json:"starts_at"`
	EndsAt               *string `json:"ends_at"`
}

// activityTable 是一張桌次；position 決定擺放順序。
type activityTable struct {
	Name     string `json:"name"`
	Seats    int    `json:"seats"`
	Position int    `json:"position"`
}

// activityGroup 是一個賓客群組；賓客以名稱加入。Position 是主辦方排定的
// 顯示順序，舊版檔案沒有這個欄位（讀作 0），匯入時依群組在檔案中的排列
// 順序編號，導出再導入也不會亂序。
type activityGroup struct {
	Name     string `json:"name"`
	Position int    `json:"position,omitempty"`
}

// activityGuest 是一位賓客。帳號與密碼照原樣匯出（主辦方需要發放），
// 留空匯入時會自動產生。Table 為桌次名稱，未入座時為 null。
type activityGuest struct {
	Name        string   `json:"name"`
	PersonCount int      `json:"person_count"`
	Account     string   `json:"account"`
	Password    string   `json:"password"`
	Table       *string  `json:"table,omitempty"`
	Groups      []string `json:"groups,omitempty"`
}

// activityGift 是一筆禮金紀錄；GuestAccount 連結同檔案的賓客，未連結
// 時為 null（禮到人未到）。
type activityGift struct {
	Name         string  `json:"name"`
	Amount       *int64  `json:"amount,omitempty"`
	Description  *string `json:"description,omitempty"`
	GuestAccount *string `json:"guest_account,omitempty"`
}

// exportActivity streams one gathering as a JSON download.
func (h *Handler) exportActivity(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	file, err := h.activityFile(r, g)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	name := exportFileName(g)
	// The plain filename keeps old browsers happy; filename* carries the
	// Chinese display name for the ones that understand RFC 5987.
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition",
		`attachment; filename="gathering.json"; filename*=UTF-8''`+url.PathEscape(name))
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(file); err != nil {
		// The response has started; nothing to do but fail silently.
		_ = err
	}
}

// activityFile loads one gathering's settings and every row the export
// carries, translating the rows' UUID links into the names the file uses.
func (h *Handler) activityFile(r *http.Request, g *model.Gathering) (activityFile, error) {
	ctx := r.Context()
	db := h.db.WithContext(ctx)
	var tables []model.Table
	if err := db.Where("gathering_id = ?", g.ID).
		Order("position ASC, created_at ASC").
		Find(&tables).Error; err != nil {
		return activityFile{}, err
	}
	var groups []model.GuestGroup
	if err := db.Where("gathering_id = ?", g.ID).
		Order(guestGroupOrder).
		Find(&groups).Error; err != nil {
		return activityFile{}, err
	}
	var guests []model.Guest
	if err := db.Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&guests).Error; err != nil {
		return activityFile{}, err
	}
	var gifts []model.Gift
	if err := db.Where("gathering_id = ?", g.ID).
		Order("created_at ASC").
		Find(&gifts).Error; err != nil {
		return activityFile{}, err
	}

	groupIDs := make([]uuid.UUID, len(groups))
	for i, group := range groups {
		groupIDs[i] = group.ID
	}
	var members []model.GuestGroupMember
	if len(groupIDs) > 0 {
		if err := db.Where("group_id IN ?", groupIDs).Find(&members).Error; err != nil {
			return activityFile{}, err
		}
	}

	tableNames := make(map[uuid.UUID]string, len(tables))
	file := activityFile{
		Format:     activityFormat,
		Version:    activityVersion,
		ExportedAt: time.Now().Format(time.RFC3339),
		Gathering: activityGathering{
			Name:                 g.Name,
			Description:          g.Description,
			TimeZone:             g.TimeZone,
			TextColor:            g.TextColor,
			FireworksScale:       g.FireworksMultiplier(),
			FireworksSparks:      g.FireworksSparkCount(),
			FireworksSparkScale:  g.FireworksSparkMultiplier(),
			ScreenQRCode:         g.ScreenQRCode,
			CheckinAccountLabel:  g.CheckinAccountLabel,
			CheckinPasswordLabel: g.CheckinPasswordLabel,
			StartsAt:             activityTime(g.StartsAt),
			EndsAt:               activityTime(g.EndsAt),
		},
		Tables:      make([]activityTable, len(tables)),
		GuestGroups: make([]activityGroup, len(groups)),
		Guests:      make([]activityGuest, len(guests)),
		Gifts:       make([]activityGift, len(gifts)),
	}
	for i, tbl := range tables {
		file.Tables[i] = activityTable{Name: tbl.Name, Seats: tbl.Seats, Position: tbl.Position}
		tableNames[tbl.ID] = tbl.Name
	}
	groupNames := make(map[uuid.UUID]string, len(groups))
	for i, group := range groups {
		file.GuestGroups[i] = activityGroup{Name: group.Name, Position: group.Position}
		groupNames[group.ID] = group.Name
	}
	guestGroups := make(map[uuid.UUID][]string, len(guests))
	for _, member := range members {
		guestGroups[member.GuestID] = append(guestGroups[member.GuestID], groupNames[member.GroupID])
	}
	guestAccounts := make(map[uuid.UUID]string, len(guests))
	for i, guest := range guests {
		file.Guests[i] = activityGuest{
			Name:        guest.Name,
			PersonCount: guest.PersonCount,
			Account:     guest.Account,
			Password:    guest.Password,
			Groups:      guestGroups[guest.ID],
		}
		if guest.TableID != nil {
			if name, ok := tableNames[*guest.TableID]; ok {
				table := name
				file.Guests[i].Table = &table
			}
		}
		guestAccounts[guest.ID] = guest.Account
	}
	for i, gift := range gifts {
		file.Gifts[i] = activityGift{
			Name:        gift.Name,
			Amount:      gift.Amount,
			Description: gift.Description,
		}
		if gift.GuestID != nil {
			if account, ok := guestAccounts[*gift.GuestID]; ok {
				linked := account
				file.Gifts[i].GuestAccount = &linked
			}
		}
	}
	return file, nil
}

// activityTime renders an optional time as RFC 3339, nil when unset.
func activityTime(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

// exportFileName suggests a download name based on the gathering's own
// title, keeping the JSON extension; a nameless title falls back to a
// generic one.
func exportFileName(g *model.Gathering) string {
	name := strings.TrimSpace(g.Name)
	if name == "" {
		return "gathering.json"
	}
	if runes := []rune(name); len(runes) > 100 {
		name = string(runes[:100])
	}
	return name + ".json"
}

// importActivityForm renders the upload form.
func (h *Handler) importActivityForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	view := web.GatheringImportView{Action: "/gatherings/import"}
	view.Nav = h.navHome(acc)
	h.render.Render(w, http.StatusOK, "gathering_import", view)
}

// importActivity reads the uploaded file, validates it end to end, and
// creates a new gathering with its tables, groups, guests and gifts in
// one transaction; any problem leaves the account untouched.
func (h *Handler) importActivity(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxActivityUploadBytes)

	file, msg := readActivityFile(r)
	var plan activityPlan
	var problems []string
	if msg == "" {
		plan, problems, msg = newActivityPlan(file)
	}
	if msg != "" || len(problems) > 0 {
		h.renderImportError(w, acc, msg, problems)
		return
	}

	var id uuid.UUID
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var err error
		id, err = plan.create(tx, acc.ID)
		return err
	})
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, dashboardPath(id), http.StatusSeeOther)
}

// readActivityFile reads and decodes the uploaded JSON file. msg carries
// a user-facing whole-file problem, empty when the file decoded into the
// expected shape.
func readActivityFile(r *http.Request) (activityFile, string) {
	file, header, err := r.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return activityFile{}, "檔案大小超過上限，請縮小後重試。"
		}
		return activityFile{}, "請選擇要匯入的 JSON 檔案。"
	}
	defer file.Close()
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".json") {
		return activityFile{}, "請上傳 .json 格式的活動檔案。"
	}
	data, err := io.ReadAll(file)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return activityFile{}, "檔案大小超過上限，請縮小後重試。"
		}
		return activityFile{}, "無法讀取上傳的檔案，請重試。"
	}
	var decoded activityFile
	if err := json.Unmarshal(data, &decoded); err != nil {
		return activityFile{}, "無法解析 JSON 檔案，請確認檔案內容未損毀。"
	}
	if decoded.Format != activityFormat {
		return activityFile{}, "這不是本系統匯出的活動檔案。"
	}
	if decoded.Version != activityVersion {
		return activityFile{}, fmt.Sprintf("不支援的檔案版本（%d），請改用目前版本匯出的檔案。", decoded.Version)
	}
	return decoded, ""
}

// activityPlan is a validated file resolved into rows ready to write:
// every ID is pre-generated so the guests can point at their table and
// groups, and the gifts at their guest, before anything hits the
// database.
type activityPlan struct {
	gathering model.Gathering
	tables    []model.Table
	groups    []model.GuestGroup
	guests    []model.Guest
	members   []model.GuestGroupMember
	gifts     []model.Gift
}

// create writes the plan in one transaction: the gathering first, then
// the rows that reference it, then the join rows and gifts.
func (p activityPlan) create(tx *gorm.DB, ownerID uuid.UUID) (uuid.UUID, error) {
	p.gathering.OwnerID = ownerID
	if err := tx.Create(&p.gathering).Error; err != nil {
		return uuid.Nil, err
	}
	id := p.gathering.ID
	for i := range p.tables {
		p.tables[i].GatheringID = id
	}
	if len(p.tables) > 0 {
		if err := tx.CreateInBatches(&p.tables, 100).Error; err != nil {
			return uuid.Nil, err
		}
	}
	for i := range p.groups {
		p.groups[i].GatheringID = id
	}
	if len(p.groups) > 0 {
		if err := tx.CreateInBatches(&p.groups, 100).Error; err != nil {
			return uuid.Nil, err
		}
	}
	for i := range p.guests {
		p.guests[i].GatheringID = id
	}
	if len(p.guests) > 0 {
		if err := tx.CreateInBatches(&p.guests, 100).Error; err != nil {
			return uuid.Nil, err
		}
	}
	if len(p.members) > 0 {
		if err := tx.CreateInBatches(&p.members, 500).Error; err != nil {
			return uuid.Nil, err
		}
	}
	for i := range p.gifts {
		p.gifts[i].GatheringID = id
	}
	if len(p.gifts) > 0 {
		if err := tx.CreateInBatches(&p.gifts, 100).Error; err != nil {
			return uuid.Nil, err
		}
	}
	return id, nil
}

// newActivityPlan validates the whole file, mirroring the create forms'
// rules: msg is a whole-file problem (missing name, too many rows) and
// problems lists per-item messages, either of which blocks the import.
// A valid file comes back fully resolved, with generated codes filled in.
func newActivityPlan(file activityFile) (activityPlan, []string, string) {
	var plan activityPlan
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	gf := file.Gathering
	if gf.Name == "" {
		return plan, nil, "檔案沒有活動名稱。"
	}
	switch {
	case utf8.RuneCountInString(gf.Name) > maxNameRunes:
		return plan, nil, "活動名稱不得超過 255 字。"
	case len(file.Tables) > maxActivityTables:
		return plan, nil, fmt.Sprintf("檔案中的桌次超過 %d 張，請分批匯入。", maxActivityTables)
	case len(file.GuestGroups) > maxActivityGroups:
		return plan, nil, fmt.Sprintf("檔案中的群組超過 %d 個，請分批匯入。", maxActivityGroups)
	case len(file.Guests) > maxActivityGuests:
		return plan, nil, fmt.Sprintf("檔案中的賓客超過 %d 位，請分批匯入。", maxActivityGuests)
	case len(file.Gifts) > maxActivityGifts:
		return plan, nil, fmt.Sprintf("檔案中的禮金紀錄超過 %d 筆，請分批匯入。", maxActivityGifts)
	}
	if gf.Description != nil && utf8.RuneCountInString(*gf.Description) > maxDescRunes {
		return plan, nil, "活動描述不得超過 1024 字。"
	}
	if utf8.RuneCountInString(gf.CheckinAccountLabel) > maxLabelRunes {
		return plan, nil, "簽到帳號標籤不得超過 255 字。"
	}
	if utf8.RuneCountInString(gf.CheckinPasswordLabel) > maxLabelRunes {
		return plan, nil, "簽到密碼標籤不得超過 255 字。"
	}
	if gf.TextColor != "" && !textColorPattern.MatchString(gf.TextColor) {
		return plan, nil, "文字顏色格式不正確，請使用 #rrggbb。"
	}
	// A file written before the gathering carried a timezone has none,
	// which keeps the server's local zone; anything else must name an
	// IANA zone so the schedule can be read in it.
	if gf.TimeZone != "" {
		if _, err := time.LoadLocation(gf.TimeZone); err != nil {
			return plan, nil, "時區代碼不正確，請使用 IANA 時區名稱，例如 Asia/Taipei。"
		}
	}
	loc := model.LocationOf(gf.TimeZone)
	// A file written before 中獎煙花大小 existed has no value, which
	// reads as the default; anything else must stay in the form's range.
	fireworksScale := gf.FireworksScale
	if fireworksScale == 0 {
		fireworksScale = model.DefaultFireworksScale
	}
	if fireworksScale < model.MinFireworksScale || fireworksScale > model.MaxFireworksScale {
		return plan, nil, "煙花大小必須是 0.5 到 2 之間的數字。"
	}
	fireworksSparks := gf.FireworksSparks
	if fireworksSparks == 0 {
		fireworksSparks = model.DefaultFireworksSparks
	}
	if fireworksSparks < model.MinFireworksSparks || fireworksSparks > model.MaxFireworksSparks {
		return plan, nil, "火花數必須是 12 到 200 的整數。"
	}
	sparkScale := gf.FireworksSparkScale
	if sparkScale == 0 {
		sparkScale = model.DefaultFireworksSparkScale
	}
	if sparkScale < model.MinFireworksSparkScale || sparkScale > model.MaxFireworksSparkScale {
		return plan, nil, "火花大小必須是 0.5 到 3 之間的數字。"
	}
	startsAt, ok := parseActivityTime(gf.StartsAt, loc)
	if !ok {
		return plan, nil, "開始時間格式不正確。"
	}
	endsAt, ok := parseActivityTime(gf.EndsAt, loc)
	if !ok {
		return plan, nil, "結束時間格式不正確。"
	}
	if startsAt != nil && endsAt != nil && !endsAt.After(*startsAt) {
		return plan, nil, "結束時間必須晚於開始時間。"
	}

	plan.gathering = model.Gathering{
		ID:                   uuid.New(),
		Name:                 gf.Name,
		Description:          gf.Description,
		TimeZone:             gf.TimeZone,
		TextColor:            gf.TextColor,
		FireworksScale:       fireworksScale,
		FireworksSparks:      fireworksSparks,
		FireworksSparkScale:  sparkScale,
		ScreenQRCode:         gf.ScreenQRCode,
		CheckinAccountLabel:  gf.CheckinAccountLabel,
		CheckinPasswordLabel: gf.CheckinPasswordLabel,
		StartsAt:             startsAt,
		EndsAt:               endsAt,
	}

	tableIDs := make(map[string]uuid.UUID, len(file.Tables))
	for i, tbl := range file.Tables {
		row := i + 1
		switch {
		case tbl.Name == "":
			add("第 %d 張桌次：請輸入桌次名稱。", row)
			continue
		case utf8.RuneCountInString(tbl.Name) > maxNameRunes:
			add("第 %d 張桌次：名稱不得超過 255 字。", row)
			continue
		case tbl.Seats < 1 || tbl.Seats > maxSeats:
			add("第 %d 張桌次：座位數必須是 1 到 %d 的整數。", row, maxSeats)
			continue
		case tbl.Position < 0:
			add("第 %d 張桌次：順序不可為負數。", row)
			continue
		}
		if _, dup := tableIDs[tbl.Name]; dup {
			add("第 %d 張桌次：名稱「%s」重複。", row, tbl.Name)
			continue
		}
		id := uuid.New()
		tableIDs[tbl.Name] = id
		plan.tables = append(plan.tables, model.Table{ID: id, Name: tbl.Name, Seats: tbl.Seats, Position: tbl.Position})
	}

	groupIDs := make(map[string]uuid.UUID, len(file.GuestGroups))
	for i, group := range file.GuestGroups {
		row := i + 1
		switch {
		case group.Name == "":
			add("第 %d 個群組：請輸入群組名稱。", row)
			continue
		case utf8.RuneCountInString(group.Name) > maxNameRunes:
			add("第 %d 個群組：名稱不得超過 255 字。", row)
			continue
		case group.Position < 0:
			add("第 %d 個群組：順序不可為負數。", row)
			continue
		}
		if _, dup := groupIDs[group.Name]; dup {
			add("第 %d 個群組：名稱「%s」重複。", row, group.Name)
			continue
		}
		groupID := uuid.New()
		groupIDs[group.Name] = groupID
		// A file written before groups carried an order numbers them by
		// their place in the file, which is the order it was exported in.
		position := group.Position
		if position == 0 {
			position = row
		}
		plan.groups = append(plan.groups, model.GuestGroup{ID: groupID, Name: group.Name, Position: position})
	}

	guestIDOf := make(map[string]uuid.UUID, len(file.Guests))
	accountSeen := make(map[string]int, len(file.Guests))
	passwordSeen := make(map[string]int, len(file.Guests))
	for i, guest := range file.Guests {
		row := i + 1
		if guest.Name == "" {
			add("第 %d 位賓客：請輸入賓客姓名。", row)
			continue
		}
		if utf8.RuneCountInString(guest.Name) > maxNameRunes {
			add("第 %d 位賓客：姓名不得超過 255 字。", row)
			continue
		}
		if utf8.RuneCountInString(guest.Account) > maxNameRunes {
			add("第 %d 位賓客：簽到帳號不得超過 255 字。", row)
			continue
		}
		if utf8.RuneCountInString(guest.Password) > maxNameRunes {
			add("第 %d 位賓客：簽到密碼不得超過 255 字。", row)
			continue
		}
		if guest.PersonCount < 0 {
			add("第 %d 位賓客：人數不可為負數。", row)
			continue
		}
		if guest.Account != "" {
			if first, dup := accountSeen[guest.Account]; dup {
				add("第 %d 位賓客：帳號「%s」與第 %d 位重複，請換一組。", row, guest.Account, first)
				continue
			}
		}
		if guest.Password != "" {
			if first, dup := passwordSeen[guest.Password]; dup {
				add("第 %d 位賓客：密碼與第 %d 位重複，請換一組。", row, first)
				continue
			}
		}
		var tableID *uuid.UUID
		if guest.Table != nil && *guest.Table != "" {
			id, ok := tableIDs[*guest.Table]
			if !ok {
				add("第 %d 位賓客：查無桌次「%s」。", row, *guest.Table)
				continue
			}
			tableID = &id
		}
		validGroups := true
		for _, name := range guest.Groups {
			if _, ok := groupIDs[name]; !ok {
				add("第 %d 位賓客：查無群組「%s」。", row, name)
				validGroups = false
			}
		}
		if !validGroups {
			continue
		}
		count := guest.PersonCount
		if count == 0 {
			count = 1
		}
		g := model.Guest{
			ID:          uuid.New(),
			Name:        guest.Name,
			PersonCount: count,
			Account:     guest.Account,
			Password:    guest.Password,
			TableID:     tableID,
		}
		plan.guests = append(plan.guests, g)
		if guest.Account != "" {
			accountSeen[guest.Account] = row
			guestIDOf[guest.Account] = g.ID
		}
		if guest.Password != "" {
			passwordSeen[guest.Password] = row
		}
		for _, name := range guest.Groups {
			plan.members = append(plan.members, model.GuestGroupMember{GroupID: groupIDs[name], GuestID: g.ID})
		}
	}

	// 空白帳號或密碼補上自動產生的代碼；碰撞只可能發生在同一批之內，
	// 因此在這裡補齊後再記錄，讓後續的禮金連結找得到最終帳號。
	for i := range plan.guests {
		g := &plan.guests[i]
		if g.Account == "" {
			code, err := generateImportCode(accountSeen)
			if err != nil {
				return plan, nil, "無法產生簽到帳號，請重試。"
			}
			g.Account = code
			accountSeen[code] = i + 1
			guestIDOf[code] = g.ID
		}
		if g.Password == "" {
			code, err := generateImportCode(passwordSeen)
			if err != nil {
				return plan, nil, "無法產生簽到密碼，請重試。"
			}
			g.Password = code
			passwordSeen[code] = i + 1
		}
	}

	for i, gift := range file.Gifts {
		row := i + 1
		switch {
		case gift.Name == "":
			add("第 %d 筆禮金：請輸入送禮人姓名。", row)
			continue
		case utf8.RuneCountInString(gift.Name) > maxNameRunes:
			add("第 %d 筆禮金：送禮人姓名不得超過 255 字。", row)
			continue
		}
		if gift.Description != nil && utf8.RuneCountInString(*gift.Description) > maxDescRunes {
			add("第 %d 筆禮金：描述不得超過 1024 字。", row)
			continue
		}
		if gift.Amount != nil && *gift.Amount < 1 {
			add("第 %d 筆禮金：金額必須是 1 以上的整數。", row)
			continue
		}
		if gift.Amount == nil && (gift.Description == nil || *gift.Description == "") {
			add("第 %d 筆禮金：請填寫金額或禮物描述。", row)
			continue
		}
		var guestID *uuid.UUID
		if gift.GuestAccount != nil && *gift.GuestAccount != "" {
			id, ok := guestIDOf[*gift.GuestAccount]
			if !ok {
				add("第 %d 筆禮金：查無帳號「%s」的賓客。", row, *gift.GuestAccount)
				continue
			}
			guestID = &id
		}
		plan.gifts = append(plan.gifts, model.Gift{
			ID:          uuid.New(),
			Name:        gift.Name,
			Amount:      gift.Amount,
			Description: gift.Description,
			GuestID:     guestID,
		})
	}
	return plan, problems, ""
}

// parseActivityTime accepts either RFC 3339 (what the export writes) or
// the datetime-local shape a hand-edited file may carry; nil means the
// field was absent. RFC 3339 strings carry their own offset; a bare
// datetime-local value is read in loc, the gathering's own timezone.
func parseActivityTime(s *string, loc *time.Location) (*time.Time, bool) {
	if s == nil || *s == "" {
		return nil, true
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, web.DatetimeLocalLayout, web.DatetimeLocalLayout + ":05"} {
		if t, err := time.ParseInLocation(layout, *s, loc); err == nil {
			return &t, true
		}
	}
	return nil, false
}

// renderImportError re-renders the import form with a whole-file message
// and the leading per-item problems; a long list is capped with a count
// so a systematically broken file stays readable.
func (h *Handler) renderImportError(w http.ResponseWriter, acc *model.Account, msg string, problems []string) {
	view := web.GatheringImportView{Action: "/gatherings/import"}
	view.Nav = h.navHome(acc)
	view.Error = msg
	view.Problems = problems
	if len(view.Problems) > maxActivityErrors {
		hidden := len(problems) - maxActivityErrors
		view.Problems = append(view.Problems[:maxActivityErrors:maxActivityErrors],
			fmt.Sprintf("…以及其他 %d 個問題。", hidden))
	}
	h.render.Render(w, http.StatusUnprocessableEntity, "gathering_import", view)
}
