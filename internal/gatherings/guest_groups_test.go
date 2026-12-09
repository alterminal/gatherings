package gatherings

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
		{"GET", base}, {"GET", base + "/new"}, {"POST", base},
		{"GET", item + "/edit"}, {"POST", item}, {"POST", item + "/delete"},
		{"POST", item + "/move"},
		{"GET", item + "/members"}, {"POST", item + "/members"},
	}
	for _, route := range routes {
		for _, auth := range []struct {
			name string
			req  *http.Request
			code int
		}{{"未登入", nil, http.StatusSeeOther}, {"其他主辦方", f.foreignReq, http.StatusNotFound}} {
			t.Run(route.method+route.path+auth.name, func(t *testing.T) {
				req := get(route.path, auth.req)
				if route.method == "POST" {
					req = post(t, route.path, url.Values{"name": {"不應修改"}, "guest_ids": {f.mei.ID.String()}}, auth.req)
				}
				rec := httptest.NewRecorder()
				f.srv.ServeHTTP(rec, req)
				if rec.Code != auth.code {
					t.Fatalf("狀態 = %d，預期 %d", rec.Code, auth.code)
				}
				if auth.req == nil && rec.Header().Get("Location") != "/landing" {
					t.Error("未登入未導向登入頁")
				}
			})
		}
	}
	// 同一位主辦方的其他活動也不能透過錯誤的活動路徑管理這個群組。
	for _, badID := range []string{"bad-id", uuid.NewString(), f.group.ID.String()} {
		for _, suffix := range []string{"/edit", "/members", "", "/delete", "/move"} {
			path := guestGroupsPath(f.other.ID) + "/" + badID + suffix
			req := get(path, f.ownerReq)
			if suffix == "" || suffix == "/delete" || suffix == "/move" {
				req = post(t, path, url.Values{"name": {"不應修改"}, "direction": {"up"}}, f.ownerReq)
			}
			rec := httptest.NewRecorder()
			f.srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s = %d，預期 404", path, rec.Code)
			}
		}
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, post(t, guestGroupsPath(f.other.ID)+"/"+badID+"/members", nil, f.ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("錯誤群組成員 POST = %d，預期 404", rec.Code)
		}
	}
	for _, badID := range []string{"bad-id", uuid.NewString()} {
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, get("/gatherings/"+badID+"/groups", f.ownerReq))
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
	base := guestGroupsPath(f.g.ID)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(base, f.ownerReq))
	body := rec.Body.String()
	for _, want := range []string{"共 2 個群組", "1 位成員", "0 位成員", f.group.Name, f.peers.Name, base + "/new", "管理成員", "</html>"} {
		if !strings.Contains(body, want) {
			t.Errorf("群組列表缺少 %q", want)
		}
	}
	if rec.Code != http.StatusOK || strings.Contains(body, "別場群組") || strings.Index(body, f.group.Name) > strings.Index(body, f.peers.Name) {
		t.Errorf("列表狀態、排序或隔離不正確：%d", rec.Code)
	}
	for _, tc := range []struct{ path, want string }{
		{base + "/new", "新增群組"},
		{guestGroupPath(f.g.ID, f.group.ID) + "/edit", `value="新郎親友"`},
	} {
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, get(tc.path, f.ownerReq))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("表單 %s 未正確顯示", tc.path)
		}
	}
}

func TestGuestGroupCreateUpdateValidation(t *testing.T) {
	f := guestGroupsSetup(t)
	base := guestGroupsPath(f.g.ID)
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, base, url.Values{"name": {"  大學同學  "}}, f.ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base {
		t.Fatalf("新增狀態 = %d", rec.Code)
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
			rec := httptest.NewRecorder()
			f.srv.ServeHTTP(rec, post(t, path, url.Values{"name": {tc.name}}, f.ownerReq))
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), tc.msg) {
				t.Errorf("%s 驗證 = %d，預期 422 %s", path, rec.Code, tc.msg)
			}
			if !strings.Contains(rec.Body.String(), `action="`+path+`"`) {
				t.Error("驗證失敗未保留正確的表單 action")
			}
		}
	}
	f.seedMember(t, created.ID, f.ming.ID)
	rec = httptest.NewRecorder()
	name := strings.Repeat("群", 255)
	f.srv.ServeHTTP(rec, post(t, item, url.Values{"name": {name}}, f.ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("編輯狀態 = %d", rec.Code)
	}
	var updated model.GuestGroup
	if err := f.db.First(&updated, created.ID).Error; err != nil || updated.Name != name {
		t.Fatalf("編輯未正確保存：%v", err)
	}
	f.assertMembers(t, created.ID, f.ming.ID)
	// 不同場活動可以使用相同群組名稱。
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, guestGroupsPath(f.other.ID), url.Values{"name": {f.group.Name}}, f.ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Errorf("跨活動同名群組狀態 = %d", rec.Code)
	}
}

func TestGuestGroupMembersSaveManyToMany(t *testing.T) {
	f := guestGroupsSetup(t)
	old := f.seedMember(t, f.group.ID, f.ming.ID)
	f.seedMember(t, f.peers.ID, f.ming.ID)
	path := guestGroupPath(f.g.ID, f.group.ID) + "/members"
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(path, f.ownerReq))
	body := rec.Body.String()
	for _, want := range []string{`value="` + f.ming.ID.String() + `" checked`, `value="` + f.mei.ID.String() + `">`, "目前 1 位成員", "儲存成員", "</html>"} {
		if !strings.Contains(body, want) {
			t.Errorf("成員頁面缺少 %q", want)
		}
	}
	for _, leak := range []string{f.outsider.Name, f.outsider.ID.String(), f.ming.Password, f.mei.Password} {
		if strings.Contains(body, leak) {
			t.Errorf("成員頁面洩漏 %q", leak)
		}
	}
	// 重複勾選值去重，保留既有加入時間，且不修改其他群組。
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		f.srv.ServeHTTP(rec, post(t, path, url.Values{"guest_ids": {f.ming.ID.String(), f.mei.ID.String(), f.ming.ID.String()}}, f.ownerReq))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path+"?saved=1" {
			t.Fatalf("成員保存狀態 = %d", rec.Code)
		}
		f.assertMembers(t, f.group.ID, f.ming.ID, f.mei.ID)
		f.assertMembers(t, f.peers.ID, f.ming.ID)
	}
	var kept model.GuestGroupMember
	if err := f.db.First(&kept, "group_id = ? AND guest_id = ?", f.group.ID, f.ming.ID).Error; err != nil || !kept.CreatedAt.Equal(old.CreatedAt) {
		t.Fatalf("既有加入時間未保留：%v", err)
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(path+"?saved=1", f.ownerReq))
	if !strings.Contains(rec.Body.String(), "成員名單已儲存") || !strings.Contains(rec.Body.String(), "目前 2 位成員") {
		t.Error("儲存成功提示或成員人數不正確")
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, path, url.Values{"guest_ids": {f.mei.ID.String()}}, f.ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("移出成員狀態 = %d", rec.Code)
	}
	f.assertMembers(t, f.group.ID, f.mei.ID)
	f.assertMembers(t, f.peers.ID, f.ming.ID)
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, post(t, path, nil, f.ownerReq))
	if rec.Code != http.StatusSeeOther {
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
		f.srv.ServeHTTP(rec, post(t, path, url.Values{"guest_ids": {f.mei.ID.String(), id}}, f.ownerReq))
		if rec.Code != http.StatusNotFound {
			t.Errorf("非法成員 %q = %d，預期 404", id, rec.Code)
		}
		f.assertMembers(t, f.group.ID, f.ming.ID)
	}
	req := httptest.NewRequest("POST", path, strings.NewReader("guest_ids=%zz"))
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
	f.srv.ServeHTTP(rec, post(t, path, url.Values{"guest_ids": {f.mei.ID.String()}}, f.ownerReq))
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
	f.srv.ServeHTTP(rec, post(t, guestGroupPath(f.g.ID, f.group.ID)+"/delete", nil, f.ownerReq))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != guestGroupsPath(f.g.ID) {
		t.Fatalf("刪除狀態 = %d", rec.Code)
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
	f.srv.ServeHTTP(rec, post(t, guestGroupPath(f.g.ID, f.group.ID)+"/members", url.Values{"guest_ids": raw}, f.ownerReq))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("跨批次儲存狀態 = %d", rec.Code)
	}
	f.assertMembers(t, f.group.ID, ids...)
}

func TestGuestGroupMembersConcurrentSaves(t *testing.T) {
	f := guestGroupsSetup(t)
	path := guestGroupPath(f.g.ID, f.group.ID) + "/members"
	for i := 0; i < 5; i++ {
		requests := []*http.Request{
			post(t, path, url.Values{"guest_ids": {f.ming.ID.String()}}, f.ownerReq),
			post(t, path, url.Values{"guest_ids": {f.mei.ID.String()}}, f.ownerReq),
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
			if code := <-codes; code != http.StatusSeeOther {
				t.Fatalf("並行儲存狀態 = %d", code)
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
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "還沒有任何群組") {
		t.Error("群組空列表未正確渲染")
	}
	if err := f.db.Where("gathering_id = ?", f.g.ID).Delete(&model.Guest{}).Error; err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	f.srv.ServeHTTP(rec, get(guestGroupPath(f.g.ID, f.group.ID)+"/members", f.ownerReq))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "還沒有任何賓客") || strings.Contains(rec.Body.String(), `name="guest_ids"`) {
		t.Error("成員空列表未正確渲染")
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
	list := func(t *testing.T) string {
		t.Helper()
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, get(base, f.ownerReq))
		if rec.Code != http.StatusOK {
			t.Fatalf("群組列表狀態 = %d", rec.Code)
		}
		return rec.Body.String()
	}
	move := func(groupID uuid.UUID, direction string) int {
		rec := httptest.NewRecorder()
		f.srv.ServeHTTP(rec, post(t, guestGroupPath(f.g.ID, groupID)+"/move",
			url.Values{"direction": {direction}}, f.ownerReq))
		return rec.Code
	}
	// listed 斷言目前順序，清單頁也照同一順序列出。
	listed := func(t *testing.T, want ...string) {
		t.Helper()
		names, _ := order(t)
		if got := strings.Join(names, ","); got != strings.Join(want, ",") {
			t.Fatalf("順序 = %s，預期 %s", got, strings.Join(want, ","))
		}
		body := list(t)
		at := -1
		for _, name := range want {
			next := strings.Index(body, name)
			if next <= at {
				t.Fatalf("清單頁未照 %v 排序（%s 位置 %d）", want, name, next)
			}
			at = next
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
	body := list(t)
	for _, want := range []string{
		`aria-label="「新郎親友」上移" disabled`,
		`aria-label="「大學同學」下移" disabled`,
		`name="direction" value="up"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("列表缺少 %q", want)
		}
	}
	for _, unwanted := range []string{
		`aria-label="「新郎親友」下移" disabled`,
		`aria-label="「公司同事」上移" disabled`,
		`aria-label="「公司同事」下移" disabled`,
		`aria-label="「大學同學」上移" disabled`,
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("列表不應有 %q", unwanted)
		}
	}

	if code := move(f.peers.ID, "up"); code != http.StatusSeeOther {
		t.Fatalf("上移狀態 = %d", code)
	}
	moved(t, "公司同事", "新郎親友", "大學同學")
	// 兩端再推一次不會動，順序也不會被重排成別的樣子。
	if code := move(f.peers.ID, "up"); code != http.StatusSeeOther {
		t.Fatalf("頂端上移狀態 = %d", code)
	}
	moved(t, "公司同事", "新郎親友", "大學同學")
	if code := move(third.ID, "down"); code != http.StatusSeeOther {
		t.Fatalf("底端下移狀態 = %d", code)
	}
	moved(t, "公司同事", "新郎親友", "大學同學")

	if code := move(f.peers.ID, "down"); code != http.StatusSeeOther {
		t.Fatalf("下移狀態 = %d", code)
	}
	moved(t, "新郎親友", "公司同事", "大學同學")
	if code := move(third.ID, "up"); code != http.StatusSeeOther {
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
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("新增群組狀態 = %d", rec.Code)
	}
	moved(t, "新郎親友", "大學同學", "公司同事", "新群組")
}
