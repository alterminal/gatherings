package gatherings

// 群組管理 JSON API 的測試；共用 gatherings_test.go 的輔助函式。

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/model"
)

func guestGroupsPath(gatheringID uuid.UUID) string {
	return "/api/gatherings/" + gatheringID.String() + "/groups"
}

func guestGroupPath(gatheringID, groupID uuid.UUID) string {
	return guestGroupsPath(gatheringID) + "/" + groupID.String()
}

type guestGroupsFixture struct {
	db                   *gorm.DB
	srv                  http.Handler
	ownerReq, foreignReq *http.Request
	g, other             model.Gathering
	group, peers         model.GuestGroup
	ming, mei, outsider  model.Guest
}

func guestGroupsSetup(t *testing.T) guestGroupsFixture {
	t.Helper()
	db := testDB(t)
	owner, ownerReq := signIn(t, db, "owner@example.com")
	_, foreignReq := signIn(t, db, "foreign@example.com")
	f := guestGroupsFixture{db: db, srv: newServer(t, db), ownerReq: ownerReq, foreignReq: foreignReq,
		g: model.Gathering{OwnerID: owner.ID, Name: "婚宴"}, other: model.Gathering{OwnerID: owner.ID, Name: "尾牙"}}
	for _, g := range []*model.Gathering{&f.g, &f.other} {
		if err := db.Create(g).Error; err != nil {
			t.Fatal(err)
		}
	}
	f.group = model.GuestGroup{GatheringID: f.g.ID, Name: "新郎親友", CreatedAt: time.Now().Add(-time.Hour)}
	f.peers = model.GuestGroup{GatheringID: f.g.ID, Name: "公司同事"}
	f.ming = model.Guest{GatheringID: f.g.ID, Name: "王小明", Account: "WANG01", Password: "SECRET01"}
	f.mei = model.Guest{GatheringID: f.g.ID, Name: "李小美", Account: "LEE02", Password: "SECRET02"}
	f.outsider = model.Guest{GatheringID: f.other.ID, Name: "別場賓客", Account: "OTHER", Password: "SECRET03"}
	for _, record := range []any{&f.group, &f.peers, &f.ming, &f.mei, &f.outsider} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f guestGroupsFixture) seedMember(t *testing.T, groupID, guestID uuid.UUID) model.GuestGroupMember {
	t.Helper()
	// PostgreSQL 時間欄位精度為微秒，先對齊精度再比對保留的加入時間。
	member := model.GuestGroupMember{GroupID: groupID, GuestID: guestID, CreatedAt: time.Now().Add(-time.Hour).Truncate(time.Microsecond)}
	if err := f.db.Create(&member).Error; err != nil {
		t.Fatal(err)
	}
	return member
}

func (f guestGroupsFixture) assertMembers(t *testing.T, groupID uuid.UUID, ids ...uuid.UUID) {
	t.Helper()
	var members []model.GuestGroupMember
	if err := f.db.Where("group_id = ?", groupID).Find(&members).Error; err != nil {
		t.Fatal(err)
	}
	if len(members) != len(ids) {
		t.Fatalf("成員數 = %d，預期 %d", len(members), len(ids))
	}
	want := make(map[uuid.UUID]bool)
	for _, id := range ids {
		want[id] = true
	}
	for _, member := range members {
		if !want[member.GuestID] {
			t.Errorf("非預期的成員：%s", member.GuestID)
		}
	}
}

func TestGuestGroupsAccessControl(t *testing.T) {
	f := guestGroupsSetup(t)
	f.seedMember(t, f.group.ID, f.ming.ID)
	base := guestGroupsPath(f.g.ID)
	item := guestGroupPath(f.g.ID, f.group.ID)
	routes := []struct{ method, path string }{
		{"GET", base}, {"POST", base},
		{"GET", item}, {"PUT", item}, {"DELETE", item},
		{"POST", item + "/move"},
		{"GET", item + "/members"}, {"PUT", item + "/members"},
	}
	for _, route := range routes {
		for _, auth := range []struct {
			name string
			req  *http.Request
			code int
		}{{"未登入", nil, http.StatusUnauthorized}, {"其他主辦方", f.foreignReq, http.StatusNotFound}} {
			t.Run(route.method+route.path+auth.name, func(t *testing.T) {
				body := url.Values{"name": {"不應修改"}, "guest_ids": {f.mei.ID.String()}}
				var req *http.Request
				switch route.method {
				case "GET":
					req = get(route.path, auth.req)
				case "PUT":
					req = put(t, route.path, body, auth.req)
				case "DELETE":
					req = deleteReq(t, route.path, auth.req)
				default:
					req = post(t, route.path, body, auth.req)
				}
				rec := httptest.NewRecorder()
				f.srv.ServeHTTP(rec, req)
				if rec.Code != auth.code {
					t.Fatalf("狀態 = %d，預期 %d", rec.Code, auth.code)
				}
			})
		}
	}
	// 同一位主辦方的其他活動也不能透過錯誤的活動路徑管理這個群組。
	for _, badID := range []string{"bad-id", uuid.NewString(), f.group.ID.String()} {
		base := guestGroupsPath(f.other.ID) + "/" + badID
		for _, req := range []*http.Request{
			get(base, f.ownerReq),
			put(t, base, url.Values{"name": {"不應修改"}}, f.ownerReq),
			deleteReq(t, base, f.ownerReq),
			post(t, base+"/move", url.Values{"direction": {"up"}}, f.ownerReq),
			get(base+"/members", f.ownerReq),
			put(t, base+"/members", nil, f.ownerReq),
		} {
			rec := httptest.NewRecorder()
			f.srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s = %d，預期 404", req.Method, req.URL.Path, rec.Code)
			}
		}
	}
	for _, badID := range []string{"bad-id", uuid.NewString()} {
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, get("/api/gatherings/"+badID+"/groups", f.ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("不存在的活動 = %d，預期 404", rec.Code)
		}
	}
	f.assertMembers(t, f.group.ID, f.ming.ID)
	var group model.GuestGroup
	if err := f.db.First(&group, f.group.ID).Error; err != nil || group.Name != f.group.Name {
		t.Fatalf("未授權操作改動群組：%v %q", err, group.Name)
	}
}

func TestGuestGroupsListAndForms(t *testing.T) {
	f := guestGroupsSetup(t)
	f.seedMember(t, f.group.ID, f.ming.ID)
	other := model.GuestGroup{GatheringID: f.other.ID, Name: "別場群組"}
	if err := f.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(guestGroupsPath(f.g.ID), f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("列表狀態 = %d，預期 200", rec.Code)
	}
	var payload apiGuestGroupsResponse
	decode(t, rec, &payload)
	if payload.Gathering.Name != "婚宴" {
		t.Errorf("活動名稱 = %q，預期 婚宴", payload.Gathering.Name)
	}
	if len(payload.Groups) != 2 {
		t.Fatalf("群組數 = %d，預期 2", len(payload.Groups))
	}
	if payload.Groups[0].Name != f.group.Name || payload.Groups[0].MemberCount != 1 || !payload.Groups[0].CanMoveDown || payload.Groups[0].CanMoveUp {
		t.Errorf("groups[0] = %+v", payload.Groups[0])
	}
	if payload.Groups[1].Name != f.peers.Name || payload.Groups[1].MemberCount != 0 || !payload.Groups[1].CanMoveUp || payload.Groups[1].CanMoveDown {
		t.Errorf("groups[1] = %+v", payload.Groups[1])
	}
	for _, group := range payload.Groups {
		if group.Name == "別場群組" {
			t.Error("列表洩漏別場活動的群組")
		}
	}
	// 單一讀取（編輯表單載入用）。
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(guestGroupPath(f.g.ID, f.group.ID), f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("讀取群組狀態 = %d，預期 200", rec.Code)
	}
	var detail apiGuestGroup
	decode(t, rec, &detail)
	if detail.Name != f.group.Name || detail.MemberCount != 1 {
		t.Errorf("單一讀取 = %+v", detail)
	}
}

func TestGuestGroupCreateUpdateValidation(t *testing.T) {
	f := guestGroupsSetup(t)
	base := guestGroupsPath(f.g.ID)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, base, url.Values{"name": {"  大學同學  "}}, f.ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("新增狀態 = %d，預期 201", rec.Code)
	}
	var created model.GuestGroup
	if err := f.db.First(&created, "gathering_id = ? AND name = ?", f.g.ID, "大學同學").Error; err != nil {
		t.Fatal(err)
	}
	item := guestGroupPath(f.g.ID, created.ID)
	for _, path := range []string{base, item} {
		for _, tc := range []struct{ name, msg string }{
			{"  ", "請輸入群組名稱"}, {strings.Repeat("群", 256), "群組名稱不得超過 255 字"},
			{f.group.Name, "這場活動已有同名群組"},
		} {
			var req *http.Request
			if path == base {
				req = post(t, path, url.Values{"name": {tc.name}}, f.ownerReq)
			} else {
				req = put(t, path, url.Values{"name": {tc.name}}, f.ownerReq)
			}
			rec := httptest.NewRecorder()
			f.srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tc.msg) {
				t.Errorf("%s 驗證 = %d %s，預期 422 %s", path, rec.Code, rec.Body.String(), tc.msg)
			}
		}
	}
	f.seedMember(t, created.ID, f.ming.ID)
	rec = httptest.NewRecorder()
	name := strings.Repeat("群", 255)
	f.srv.ServeHTTP(rec, put(t, item, url.Values{"name": {name}}, f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("編輯狀態 = %d，預期 200", rec.Code)
	}
	var updated model.GuestGroup
	if err := f.db.First(&updated, created.ID).Error; err != nil || updated.Name != name {
		t.Fatalf("編輯未正確保存：%v", err)
	}
	f.assertMembers(t, created.ID, f.ming.ID)
	// 不同場活動可以使用相同群組名稱。
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, guestGroupsPath(f.other.ID), url.Values{"name": {f.group.Name}}, f.ownerReq))
	if rec.Code != http.StatusCreated {
		t.Errorf("跨活動同名群組狀態 = %d，預期 201", rec.Code)
	}
}

func TestGuestGroupMembersSaveManyToMany(t *testing.T) {
	f := guestGroupsSetup(t)
	old := f.seedMember(t, f.group.ID, f.ming.ID)
	f.seedMember(t, f.peers.ID, f.ming.ID)
	path := guestGroupPath(f.g.ID, f.group.ID) + "/members"
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(path, f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("成員讀取狀態 = %d，預期 200", rec.Code)
	}
	var payload apiGroupMembersResponse
	decode(t, rec, &payload)
	if payload.MemberCount != 1 || len(payload.Guests) != 2 {
		t.Fatalf("成員頁面 = %+v", payload)
	}
	if !payload.Guests[0].Selected || payload.Guests[1].Selected {
		t.Errorf("勾選狀態不正確：%+v", payload.Guests)
	}
	if payload.Guests[0].Name != f.ming.Name || payload.Guests[0].Account != f.ming.Account {
		t.Errorf("成員欄位不正確：%+v", payload.Guests[0])
	}
	for _, leak := range []string{f.outsider.Name, f.outsider.ID.String(), f.ming.Password, f.mei.Password} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("成員頁面洩漏 %q", leak)
		}
	}
	// 重複勾選值去重，保留既有加入時間，且不修改其他群組。
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		f.srv.ServeHTTP(rec, put(t, path, url.Values{"guest_ids": {f.ming.ID.String(), f.mei.ID.String(), f.ming.ID.String()}}, f.ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("成員保存狀態 = %d，預期 200", rec.Code)
		}
		f.assertMembers(t, f.group.ID, f.ming.ID, f.mei.ID)
		f.assertMembers(t, f.peers.ID, f.ming.ID)
	}
	var kept model.GuestGroupMember
	if err := f.db.First(&kept, "group_id = ? AND guest_id = ?", f.group.ID, f.ming.ID).Error; err != nil || !kept.CreatedAt.Equal(old.CreatedAt) {
		t.Fatalf("既有加入時間未保留：%v", err)
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(path, f.ownerReq))
	decode(t, rec, &payload)
	if payload.MemberCount != 2 {
		t.Errorf("成員人數 = %d，預期 2", payload.MemberCount)
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, put(t, path, url.Values{"guest_ids": {f.mei.ID.String()}}, f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("移出成員狀態 = %d", rec.Code)
	}
	f.assertMembers(t, f.group.ID, f.mei.ID)
	f.assertMembers(t, f.peers.ID, f.ming.ID)
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, put(t, path, nil, f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("清空群組狀態 = %d", rec.Code)
	}
	f.assertMembers(t, f.group.ID)
	f.assertMembers(t, f.peers.ID, f.ming.ID)
}

func TestGuestGroupMembersRejectInvalidAndRollback(t *testing.T) {
	f := guestGroupsSetup(t)
	f.seedMember(t, f.group.ID, f.ming.ID)
	path := guestGroupPath(f.g.ID, f.group.ID) + "/members"
	for _, id := range []string{"bad-id", uuid.Nil.String(), uuid.NewString(), f.outsider.ID.String()} {
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, put(t, path, url.Values{"guest_ids": {f.mei.ID.String(), id}}, f.ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("非法成員 %q = %d，預期 404", id, rec.Code)
		}
		f.assertMembers(t, f.group.ID, f.ming.ID)
	}
	req := httptest.NewRequest("PUT", path, strings.NewReader("guest_ids=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", f.ownerReq.Header.Get("Cookie"))
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("損壞的表單 = %d，預期 422", rec.Code)
	}
	f.assertMembers(t, f.group.ID, f.ming.ID)

	// 在刪除未勾選成員後模擬新增失敗，確認交易回滾至原名單。
	callback := "test:reject_group_members"
	if err := f.db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Name == "GuestGroupMember" {
			tx.AddError(errors.New("模擬成員寫入失敗"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.db.Callback().Create().Remove(callback) })
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, put(t, path, url.Values{"guest_ids": {f.mei.ID.String()}}, f.ownerReq))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("模擬寫入失敗 = %d，預期 500", rec.Code)
	}
	f.assertMembers(t, f.group.ID, f.ming.ID)
}

func TestGuestGroupDeleteKeepsGuestsAndOtherMemberships(t *testing.T) {
	f := guestGroupsSetup(t)
	f.seedMember(t, f.group.ID, f.ming.ID)
	f.seedMember(t, f.group.ID, f.mei.ID)
	f.seedMember(t, f.peers.ID, f.ming.ID)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, deleteReq(t, guestGroupPath(f.g.ID, f.group.ID), f.ownerReq))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("刪除狀態 = %d，預期 204", rec.Code)
	}
	if err := f.db.First(&model.GuestGroup{}, f.group.ID).Error; !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("群組未刪除：%v", err)
	}
	for _, id := range []uuid.UUID{f.ming.ID, f.mei.ID} {
		if err := f.db.First(&model.Guest{}, id).Error; err != nil {
			t.Errorf("賓客被刪除：%v", err)
		}
	}
	f.assertMembers(t, f.group.ID)
	f.assertMembers(t, f.peers.ID, f.ming.ID)
}

func TestGuestGroupMembersLargeBatch(t *testing.T) {
	f := guestGroupsSetup(t)
	guests := make([]model.Guest, 205)
	ids := make([]uuid.UUID, len(guests))
	raw := make([]string, len(guests))
	for i := range guests {
		id := uuid.New()
		ids[i], raw[i] = id, id.String()
		guests[i] = model.Guest{ID: id, GatheringID: f.g.ID, Name: "批量賓客", Account: id.String(), Password: id.String()}
	}
	if err := f.db.CreateInBatches(&guests, 100).Error; err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, put(t, guestGroupPath(f.g.ID, f.group.ID)+"/members", url.Values{"guest_ids": raw}, f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("跨批次儲存狀態 = %d，預期 200", rec.Code)
	}
	f.assertMembers(t, f.group.ID, ids...)
}

func TestGuestGroupMembersConcurrentSaves(t *testing.T) {
	f := guestGroupsSetup(t)
	path := guestGroupPath(f.g.ID, f.group.ID) + "/members"
	for i := 0; i < 5; i++ {
		requests := []*http.Request{
			put(t, path, url.Values{"guest_ids": {f.ming.ID.String()}}, f.ownerReq),
			put(t, path, url.Values{"guest_ids": {f.mei.ID.String()}}, f.ownerReq),
		}
		start := make(chan struct{})
		codes := make(chan int, 2)
		for _, req := range requests {
			go func(req *http.Request) {
				<-start
				rec := httptest.NewRecorder()
				f.srv.ServeHTTP(rec, req)
				codes <- rec.Code
			}(req)
		}
		close(start)
		for j := 0; j < 2; j++ {
			if code := <-codes; code != http.StatusOK {
				t.Fatalf("並行儲存狀態 = %d，預期 200", code)
			}
		}
		var members []model.GuestGroupMember
		if err := f.db.Where("group_id = ?", f.group.ID).Find(&members).Error; err != nil {
			t.Fatal(err)
		}
		if len(members) != 1 || (members[0].GuestID != f.ming.ID && members[0].GuestID != f.mei.ID) {
			t.Fatalf("並行儲存後名單混合：%v", members)
		}
	}
}

func TestGuestGroupsEmptyStates(t *testing.T) {
	f := guestGroupsSetup(t)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(guestGroupsPath(f.other.ID), f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("群組空列表狀態 = %d，預期 200", rec.Code)
	}
	var groups apiGuestGroupsResponse
	decode(t, rec, &groups)
	if len(groups.Groups) != 0 {
		t.Errorf("群組空列表 = %+v，預期 0 個", groups.Groups)
	}
	if err := f.db.Where("gathering_id = ?", f.g.ID).Delete(&model.Guest{}).Error; err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(guestGroupPath(f.g.ID, f.group.ID)+"/members", f.ownerReq))
	if rec.Code != http.StatusOK {
		t.Fatalf("成員空列表狀態 = %d，預期 200", rec.Code)
	}
	var members apiGroupMembersResponse
	decode(t, rec, &members)
	if len(members.Guests) != 0 {
		t.Errorf("成員空列表 = %+v，預期 0 位", members.Guests)
	}
}

// TestGuestGroupOrderAndMove covers the host's ordering: rows written
// before groups carried a position keep their creation order, the arrows
// swap neighbours and renumber the whole list, the ends are no-ops, and a
// new group joins the end.
func TestGuestGroupOrderAndMove(t *testing.T) {
	f := guestGroupsSetup(t)
	// 兩筆舊資料都沒有順序（0），先前的建立時間決定它們的先後。
	if err := f.db.Model(&model.GuestGroup{}).Where("id = ?", f.peers.ID).
		UpdateColumn("created_at", time.Now().Add(-30*time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	third := model.GuestGroup{GatheringID: f.g.ID, Name: "大學同學",
		CreatedAt: time.Now().Add(-10 * time.Minute)}
	if err := f.db.Create(&third).Error; err != nil {
		t.Fatal(err)
	}
	base := guestGroupsPath(f.g.ID)

	order := func(t *testing.T) ([]string, []int) {
		t.Helper()
		var groups []model.GuestGroup
		if err := f.db.Where("gathering_id = ?", f.g.ID).
			Order("position ASC, created_at ASC, id ASC").Find(&groups).Error; err != nil {
			t.Fatal(err)
		}
		names := make([]string, len(groups))
		positions := make([]int, len(groups))
		for i, group := range groups {
			names[i], positions[i] = group.Name, group.Position
		}
		return names, positions
	}
	list := func(t *testing.T) apiGuestGroupsResponse {
		t.Helper()
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, get(base, f.ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("群組列表狀態 = %d", rec.Code)
		}
		var payload apiGuestGroupsResponse
		decode(t, rec, &payload)
		return payload
	}
	move := func(groupID uuid.UUID, direction string) int {
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, post(t, guestGroupPath(f.g.ID, groupID)+"/move",
			url.Values{"direction": {direction}}, f.ownerReq))
		return rec.Code
	}
	// listed 斷言目前順序，清單 API 也照同一順序列出。
	listed := func(t *testing.T, want ...string) {
		t.Helper()
		names, _ := order(t)
		if got := strings.Join(names, ","); got != strings.Join(want, ",") {
			t.Fatalf("順序 = %s，預期 %s", got, strings.Join(want, ","))
		}
		payload := list(t)
		got := make([]string, len(payload.Groups))
		for i, group := range payload.Groups {
			got[i] = group.Name
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("清單 API 順序 = %v，預期 %v", got, want)
		}
	}
	// moved 另外斷言整串已重新編號成 1..n。
	moved := func(t *testing.T, want ...string) {
		t.Helper()
		listed(t, want...)
		_, positions := order(t)
		for i, position := range positions {
			if position != i+1 {
				t.Errorf("第 %d 個群組的順序 = %d，預期重新編號為 %d", i+1, position, i+1)
			}
		}
	}

	listed(t, "新郎親友", "公司同事", "大學同學")
	payload := list(t)
	if payload.Groups[0].CanMoveUp || !payload.Groups[0].CanMoveDown ||
		!payload.Groups[1].CanMoveUp || !payload.Groups[1].CanMoveDown ||
		!payload.Groups[2].CanMoveUp || payload.Groups[2].CanMoveDown {
		t.Errorf("箭頭可用狀態不正確：%+v", payload.Groups)
	}

	if code := move(f.peers.ID, "up"); code != http.StatusOK {
		t.Fatalf("上移狀態 = %d，預期 200", code)
	}
	moved(t, "公司同事", "新郎親友", "大學同學")
	// 兩端再推一次不會動，順序也不會被重排成別的樣子。
	if code := move(f.peers.ID, "up"); code != http.StatusOK {
		t.Fatalf("頂端上移狀態 = %d", code)
	}
	moved(t, "公司同事", "新郎親友", "大學同學")
	if code := move(third.ID, "down"); code != http.StatusOK {
		t.Fatalf("底端下移狀態 = %d", code)
	}
	moved(t, "公司同事", "新郎親友", "大學同學")

	if code := move(f.peers.ID, "down"); code != http.StatusOK {
		t.Fatalf("下移狀態 = %d", code)
	}
	moved(t, "新郎親友", "公司同事", "大學同學")
	if code := move(third.ID, "up"); code != http.StatusOK {
		t.Fatalf("上移狀態 = %d", code)
	}
	moved(t, "新郎親友", "大學同學", "公司同事")

	// 不認得的方向、別場活動的群組都不能改動順序。
	if code := move(f.group.ID, "sideways"); code != http.StatusNotFound {
		t.Errorf("無效方向狀態 = %d，預期 404", code)
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, guestGroupPath(f.g.ID, f.group.ID)+"/move", url.Values{}, f.ownerReq))
	if rec.Code != http.StatusNotFound {
		t.Errorf("缺少方向狀態 = %d，預期 404", rec.Code)
	}
	outsider := model.GuestGroup{GatheringID: f.other.ID, Name: "別場群組"}
	if err := f.db.Create(&outsider).Error; err != nil {
		t.Fatal(err)
	}
	if code := move(outsider.ID, "up"); code != http.StatusNotFound {
		t.Errorf("別場群組上移狀態 = %d，預期 404", code)
	}
	if code := move(uuid.New(), "up"); code != http.StatusNotFound {
		t.Errorf("不存在的群組狀態 = %d，預期 404", code)
	}
	moved(t, "新郎親友", "大學同學", "公司同事")

	// 新群組接在最後。
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, base, url.Values{"name": {"新群組"}}, f.ownerReq))
	if rec.Code != http.StatusCreated {
		t.Fatalf("新增群組狀態 = %d，預期 201", rec.Code)
	}
	moved(t, "新郎親友", "大學同學", "公司同事", "新群組")
}
