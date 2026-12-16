package web

import (
	"html/template"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

// gid and tid are stable IDs for building expected hrefs.
var (
	gid = uuid.MustParse("08ecb7d8-92b1-4c69-a5c5-93a0959e6f82")
	tid = uuid.MustParse("11111111-1111-1111-1111-111111111111")
)

// TestRenderNav renders every page with representative view data and
// checks the navigation bar's sign-in state. Render swallows template
// execution errors (the response has already started), so a view that
// lacks Nav would silently truncate the page — this test is the guard.
func TestRenderNav(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	cases := []struct {
		page    string
		data    any
		want    []string
		notWant []string
	}{
		{
			page: "login",
			data: LoginView{Error: "系統發生錯誤，請稍後再試。"},
			want: []string{`<header class="nav">`, `href="/login"`, "系統發生錯誤，請稍後再試。"},
			// 登出 is only rendered for signed-in visitors.
			notWant: []string{"登出"},
		},
		{
			page: "gatherings",
			data: GatheringsView{
				Nav:        Nav{SignedIn: true, Label: "王小明"},
				Gatherings: []model.Gathering{{ID: gid, Name: "年終尾牙"}},
			},
			want: []string{`<aside class="sidebar">`, "王小明", `action="/logout"`, "登出", "年終尾牙", `href="/gatherings/new"`},
			// A nil GatheringID must hide the sidebar's section group
			// entirely — {{if .Nav.GatheringID}} on the [16]byte array
			// would always be true, leaking nil-UUID links. Match the
			// class attribute, not "side-group" alone: the stylesheet
			// defines .side-group on every page.
			notWant: []string{`class="side-group"`, "00000000-0000-0000-0000-000000000000"},
		},
		{
			page: "gatherings",
			data: GatheringsView{Nav: Nav{SignedIn: true, Label: "王小明"}},
			want: []string{`<aside class="sidebar">`, "還沒有任何活動", `href="/gatherings/new"`, `href="/gatherings/import"`},
		},
		{
			page: "gathering_form",
			data: GatheringFormView{
				Nav:         Nav{SignedIn: true, Label: "王小明"},
				Form:        GatheringForm{Name: "年終尾牙"},
				Action:      "/gatherings",
				Title:       "建立活動",
				SubmitLabel: "建立活動",
			},
			want: []string{`<aside class="sidebar">`, "建立活動", `action="/gatherings"`, `value="年終尾牙"`, `type="datetime-local"`, `name="text_color"`, `type="color"`, `name="fireworks_scale"`, `name="fireworks_sparks"`, `name="fireworks_spark_scale"`, `type="number"`, `name="checkin_account_label"`, `name="checkin_password_label"`},
			// Delete and export are only rendered when editing, and only the
			// edit form saves in place (data-stay) — creating must end up on
			// the list.
			notWant: []string{"刪除活動", "匯出活動資料", `data-stay="1"`},
		},
		{
			page: "gathering_form",
			data: GatheringFormView{
				Nav:          Nav{SignedIn: true, Label: "王小明"},
				Action:       "/gatherings/08ecb7d8-92b1-4c69-a5c5-93a0959e6f82",
				Title:        "編輯活動",
				SubmitLabel:  "儲存變更",
				Stay:         true,
				DeleteAction: "/gatherings/08ecb7d8-92b1-4c69-a5c5-93a0959e6f82/delete",
				ExportAction: "/gatherings/08ecb7d8-92b1-4c69-a5c5-93a0959e6f82/export",
				Error:        "結束時間必須晚於開始時間。",
			},
			want: []string{"編輯活動", "儲存變更", "刪除活動", "/delete", "結束時間必須晚於開始時間。", "匯出活動資料", "/export", `data-stay="1"`, "儲存中…"},
		},
		{
			page: "gathering_import",
			data: GatheringImportView{
				Nav:      Nav{SignedIn: true, Label: "王小明"},
				Action:   "/gatherings/import",
				Error:    "無法解析 JSON 檔案，請確認檔案內容未損毀。",
				Problems: []string{"第 1 位賓客：請輸入賓客姓名。"},
			},
			want: []string{`<aside class="sidebar">`, "匯入活動", `action="/gatherings/import"`, `accept=".json,application/json"`, "無法解析 JSON 檔案", "第 1 位賓客"},
		},
		{
			page: "dashboard",
			data: DashboardView{
				Nav:       Nav{SignedIn: true, Label: "王小明"},
				Gathering: model.Gathering{ID: gid, Name: "年終尾牙"},
				UpdatedAt: time.Now(),
			},
			want: []string{"現場總覽", "年終尾牙", `href="/gatherings/` + gid.String() + `/export"`, "匯出 JSON"},
		},
		{
			// 隨機生成已移到測試數據頁，賓客清單只留管理操作。
			page: "guests",
			data: GuestsView{
				Nav:       Nav{SignedIn: true, Label: "王小明"},
				Gathering: model.Gathering{ID: gid, Name: "年終尾牙"},
			},
			want: []string{
				"還沒有任何賓客",
				// 名單的操作走 API：容器帶著重新整理的狀態網址，表單帶著
				// 委派用的記號與確認訊息，腳本改以 fetch 送出。
				`id="guests-body"`,
				`data-state-url="/gatherings/` + gid.String() + `/guests/state"`,
				`data-refresh`,
				"headers: { Accept: 'application/json' }",
				"document.getElementById('guests-body')",
			},
			notWant: []string{"隨機生成", "data-random-guests"},
		},
		{
			page: "guests",
			data: GuestsView{
				Nav:            Nav{SignedIn: true, Label: "王小明"},
				Gathering:      model.Gathering{ID: gid, Name: "年終尾牙"},
				Guests:         []model.Guest{{ID: tid, Name: "王小明", Account: "ABC234", Password: "XYZ789"}},
				CheckedInCount: 0,
			},
			want: []string{"賓客管理", "王小明", "ABC234", `data-guests-form`, `data-confirm=`, `/guests/` + tid.String() + `/delete`},
		},
		{
			// 測試數據頁集中放所有產生測試資料的工具。
			page: "testdata",
			data: TestDataView{
				Nav:       Nav{SignedIn: true, Label: "王小明", GatheringID: gid, GatheringName: "年終尾牙", Active: "testdata"},
				Gathering: model.Gathering{ID: gid, Name: "年終尾牙"},
			},
			want: []string{
				`<aside class="sidebar">`, "測試數據", "隨機賓客", "隨機獎項",
				"data-random-guests", `data-action="/gatherings/` + gid.String() + `/guests"`,
				"data-random-prizes", `data-action="/gatherings/` + gid.String() + `/prizes"`,
				"位賓客", "個獎項", "確定要新增", `href="/gatherings/` + gid.String() + `/guests"`, `href="/gatherings/` + gid.String() + `/prizes"`,
				`class="side-link active" href="/gatherings/` + gid.String() + `/testdata"`,
			},
		},
		{
			page: "guest_form",
			data: GuestFormView{
				Nav:         Nav{SignedIn: true, Label: "王小明"},
				GatheringID: gid,
				Form:        GuestForm{Name: "一家三口", PersonCount: "3"},
				Action:      "/gatherings/" + gid.String() + "/guests",
				Title:       "新增賓客", SubmitLabel: "新增賓客",
			},
			want: []string{`name="person_count" type="number" value="3"`, `min="1" step="1"`, "僅用於座位安排", `action="/gatherings/` + gid.String() + `/guests"`},
		},
		{
			page: "seating",
			data: SeatingView{
				Nav:         Nav{SignedIn: true, Label: "王小明"},
				Gathering:   model.Gathering{ID: gid, Name: "年終尾牙"},
				Tables:      []SeatedTable{{Table: model.Table{ID: tid, Name: "家庭桌", Seats: 2}, Guests: []model.Guest{{ID: tid, Name: "一家三口", PersonCount: 3}}, PersonCount: 3, Overfull: true}},
				Unseated:    []model.Guest{{ID: tid, Name: "兩人同行", PersonCount: 2}},
				SeatedCount: 3, UnseatedCount: 2, GuestTotal: 5,
			},
			want: []string{"已入座 3 / 5 人", "3/2 座", "一家三口（3 人）", "兩人同行（2 人）", "未入座（2）", `class="table-card over"`, `action="/gatherings/` + gid.String() + `/seating/` + tid.String() + `"`, `name="table_id"`},
		},
		{
			page: "tables",
			data: TablesView{
				Nav:        Nav{SignedIn: true, Label: "王小明", GatheringID: gid, GatheringName: "年終尾牙", Active: "tables"},
				Gathering:  model.Gathering{ID: gid, Name: "年終尾牙"},
				Tables:     []model.Table{{ID: tid, Name: "主桌", Seats: 12, Position: 1}},
				TotalSeats: 12,
			},
			want: []string{`<aside class="sidebar">`, "年終尾牙", "主桌", "12 座", "總座位數 12 座", `class="side-link active"`, `href="/gatherings/` + gid.String() + `/tables"`, `/gatherings/` + gid.String() + `/tables/new`, `/gatherings/` + gid.String() + `/tables/` + tid.String() + `/delete`, ">刪除</button>"},
		},
		{
			page: "tables",
			data: TablesView{Nav: Nav{SignedIn: true, Label: "王小明"}, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}},
			want: []string{`<aside class="sidebar">`, "還沒有任何桌次", `/gatherings/` + gid.String() + `/tables/new`},
		},
		{
			page: "table_form",
			data: TableFormView{
				Nav:         Nav{SignedIn: true, Label: "王小明"},
				GatheringID: gid,
				Form:        TableForm{Name: "主桌", Seats: "12", Position: "1"},
				Action:      "/gatherings/" + gid.String() + "/tables",
				Title:       "新增桌次",
				SubmitLabel: "新增桌次",
			},
			want: []string{`<aside class="sidebar">`, "新增桌次", `action="/gatherings/` + gid.String() + `/tables"`, `value="主桌"`, `value="12"`, `type="number"`},
			// Delete is only rendered when editing.
			notWant: []string{"刪除桌次"},
		},
		{
			page: "table_form",
			data: TableFormView{
				Nav:          Nav{SignedIn: true, Label: "王小明"},
				GatheringID:  gid,
				Action:       "/gatherings/" + gid.String() + "/tables/1f0d2b34-4a2d-4d70-8a2e-6b7c9d8e1a2b",
				Title:        "編輯桌次",
				SubmitLabel:  "儲存變更",
				DeleteAction: "/gatherings/" + gid.String() + "/tables/1f0d2b34-4a2d-4d70-8a2e-6b7c9d8e1a2b/delete",
				Error:        "座位數必須是 1 以上的整數。",
			},
			want: []string{"編輯桌次", "儲存變更", "刪除桌次", "/delete", "座位數必須是 1 以上的整數。"},
		},
		{
			page: "checkin",
			data: CheckinView{
				Key:       "8XQ2M7KT",
				Gathering: model.Gathering{ID: gid, Name: "文華婚宴", Status: model.GatheringStarted},
			},
			want: []string{`<header class="nav">`, "文華婚宴", "已開始", `action="/checkin/8XQ2M7KT"`, "簽到帳號", "簽到密碼", `type="text"`},
			// The form names the event but never the guest behind the key,
			// and guests never sign in. The credential field must not be a
			// password input: browsers then treat the pair as a signup form
			// and warn about a weak password the guest never chose.
			notWant: []string{"登出", "簽到成功", `type="password"`},
		},
		{
			// The host may rename the two credential fields; the page
			// then asks for what the event actually hands out.
			page: "checkin",
			data: CheckinView{
				Key: "8XQ2M7KT",
				Gathering: model.Gathering{
					ID: gid, Name: "文華婚宴", Status: model.GatheringStarted,
					CheckinAccountLabel: "姓名", CheckinPasswordLabel: "手機末四碼",
				},
			},
			want:    []string{`<label for="account">姓名</label>`, `<label for="password">手機末四碼</label>`},
			notWant: []string{"簽到帳號", "簽到密碼"},
		},
		{
			page: "checkin",
			data: CheckinView{
				Gathering: model.Gathering{ID: gid, Name: "文華婚宴"},
				Guest:     &model.Guest{Name: "王小明", CheckinAt: timePtr(time.Date(2026, 1, 2, 17, 5, 0, 0, time.Local))},
			},
			want:    []string{`<header class="nav">`, "簽到成功", "王小明", "17:05", "歡迎入場"},
			notWant: []string{"name=\"account\""},
		},
		{
			page: "checkin",
			data: CheckinView{
				Gathering:        model.Gathering{ID: gid, Name: "文華婚宴"},
				Guest:            &model.Guest{Name: "王小明", CheckinAt: timePtr(time.Date(2026, 1, 2, 17, 5, 0, 0, time.Local))},
				AlreadyCheckedIn: true,
			},
			want:    []string{"已完成簽到", "王小明", "17:05", "無需重複簽到"},
			notWant: []string{"簽到成功"},
		},
		{
			page:    "checkin",
			data:    CheckinView{NotFound: true},
			want:    []string{"找不到簽到連結", `href="/"`},
			notWant: []string{"name=\"account\""},
		},
		{
			page: "qrcodes",
			data: QRCodesView{
				// The poster page renders without any navigation.
				Nav:       Nav{Hidden: true},
				Gathering: model.Gathering{ID: gid, Name: "文華婚宴"},
				URL:       "http://example.com/checkin/8XQ2M7KT",
				QR:        template.URL("data:image/png;base64,AAAA"),
				BaseURL:   "http://example.com",
			},
			want:    []string{"文華婚宴", "全場共用一張", "連結基底 http://example.com", `src="data:image/png;base64,AAAA"`, "http://example.com/checkin/8XQ2M7KT", "掃描後輸入您的簽到帳號與密碼", `href="/gatherings/` + gid.String() + `/dashboard"`},
			notWant: []string{`<aside class="sidebar">`, `<header class="nav">`, `class="side-link`, "登出"},
		},
		{
			page:    "error",
			data:    ErrorView{},
			want:    []string{`<header class="nav">`, "發生錯誤"},
			notWant: []string{"登出"},
		},
		{
			page: "gifts",
			data: GiftsView{
				Nav:         Nav{SignedIn: true, Label: "王小明"},
				Gathering:   model.Gathering{ID: gid, Name: "年終尾牙"},
				Gifts:       []model.Gift{{ID: tid, Name: "王小明", Amount: int64ptr(6000)}, {ID: uuid.New(), Name: "陳大同", Description: strptr("花瓶一對")}},
				TotalAmount: 6000,
			},
			want: []string{`<aside class="sidebar">`, "年終尾牙", "共 2 筆", "禮金合計 6,000 元", "禮金 6,000 元", "花瓶一對", `/gatherings/` + gid.String() + `/gifts/new`, `/gatherings/` + gid.String() + `/gifts/` + tid.String() + `/delete`, ">刪除</button>"},
		},
		{
			page: "gifts",
			data: GiftsView{Nav: Nav{SignedIn: true, Label: "王小明"}, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}},
			want: []string{`<aside class="sidebar">`, "還沒有任何禮物", `/gatherings/` + gid.String() + `/gifts/new`},
		},
		{
			page: "gift_form",
			data: GiftFormView{
				Nav:         Nav{SignedIn: true, Label: "王小明"},
				GatheringID: gid,
				Guests:      []model.Guest{{ID: tid, Name: "王小明"}},
				Form:        GiftForm{Name: "王小明", GuestID: tid.String(), Amount: "6000"},
				Action:      "/gatherings/" + gid.String() + "/gifts",
				Title:       "新增禮物",
				SubmitLabel: "新增禮物",
			},
			want: []string{`<aside class="sidebar">`, "新增禮物", `action="/gatherings/` + gid.String() + `/gifts"`, `value="王小明"`, `value="6000"`, `value="` + tid.String() + `" selected`, "不連結賓客", `type="number"`},
			// Delete is only rendered when editing.
			notWant: []string{"刪除禮物"},
		},
		{
			page: "gift_form",
			data: GiftFormView{
				Nav:          Nav{SignedIn: true, Label: "王小明"},
				GatheringID:  gid,
				Action:       "/gatherings/" + gid.String() + "/gifts/1f0d2b34-4a2d-4d70-8a2e-6b7c9d8e1a2b",
				Title:        "編輯禮物",
				SubmitLabel:  "儲存變更",
				DeleteAction: "/gatherings/" + gid.String() + "/gifts/1f0d2b34-4a2d-4d70-8a2e-6b7c9d8e1a2b/delete",
				Error:        "請輸入禮金金額或禮物描述。",
			},
			want: []string{"編輯禮物", "儲存變更", "刪除禮物", "/delete", "請輸入禮金金額或禮物描述。"},
		},
		{
			page: "prizes",
			data: PrizesView{
				Nav:           Nav{SignedIn: true, Label: "王小明"},
				Gathering:     model.Gathering{ID: gid, Name: "年終尾牙"},
				Prizes:        []model.Prize{{ID: tid, Name: "頭獎：iPhone 17", Quantity: 1, Position: 2}, {ID: uuid.New(), Name: "三獎：保溫杯", Quantity: 10, Position: 1}},
				Winners:       map[uuid.UUID][]model.Winner{tid: {{ID: uuid.New(), PrizeID: tid, GuestName: "王小明"}}},
				TotalQuantity: 11,
			},
			want: []string{`<aside class="sidebar">`, "年終尾牙", "共 2 個獎項", "總名額 11 名", "頭獎：iPhone 17", "10 名 · 順序 1", `/gatherings/` + gid.String() + `/prizes/new`,
				// 清單的操作走 API：容器提供重新整理的狀態網址，表單帶著
				// 委派用的記號與確認訊息，腳本改以 fetch 送出。
				`id="prizes-body"`,
				`data-state-url="/gatherings/` + gid.String() + `/prizes/state"`,
				`data-refresh`,
				`data-prizes-form`,
				`data-confirm=`,
				`headers: { Accept: 'application/json' }`,
				`document.getElementById('prizes-body')`},
			// 刪除獎品只在編輯頁提供，清單上不再有刪除按鈕；隨機生成已移到測試數據頁。
			notWant: []string{`/prizes/` + tid.String() + `/delete`, ">刪除</button>", "刪除獎品", "隨機生成", `data-random-prizes`},
		},
		{
			page:    "prizes",
			data:    PrizesView{Nav: Nav{SignedIn: true, Label: "王小明"}, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}},
			want:    []string{`<aside class="sidebar">`, "還沒有任何獎品", `/gatherings/` + gid.String() + `/prizes/new`},
			notWant: []string{"隨機生成", `data-random-prizes`},
		},
		{
			page: "prize_form",
			data: PrizeFormView{
				Nav:         Nav{SignedIn: true, Label: "王小明"},
				GatheringID: gid,
				Form:        PrizeForm{Name: "頭獎：iPhone 17", Quantity: "1", Position: "2", DrawMethod: "group"},
				DrawMethods: []model.PrizeDrawMethod{model.PrizeDrawNormal, model.PrizeDrawGroup},
				Action:      "/gatherings/" + gid.String() + "/prizes",
				Title:       "新增獎品",
				SubmitLabel: "新增獎品",
			},
			want: []string{`<aside class="sidebar">`, "新增獎品", `action="/gatherings/` + gid.String() + `/prizes"`, `value="頭獎：iPhone 17"`, `value="1"`, `type="number"`,
				`name="draw_method"`, `<option value="normal">普通</option>`, `<option value="group" selected>群組</option>`},
			// Delete is only rendered when editing.
			notWant: []string{"刪除獎品"},
		},
		{
			page: "prize_form",
			data: PrizeFormView{
				Nav:          Nav{SignedIn: true, Label: "王小明"},
				GatheringID:  gid,
				Action:       "/gatherings/" + gid.String() + "/prizes/1f0d2b34-4a2d-4d70-8a2e-6b7c9d8e1a2b",
				Title:        "編輯獎品",
				SubmitLabel:  "儲存變更",
				DeleteAction: "/gatherings/" + gid.String() + "/prizes/1f0d2b34-4a2d-4d70-8a2e-6b7c9d8e1a2b/delete",
				Error:        "名額必須是 1 以上的整數。",
			},
			want: []string{"編輯獎品", "儲存變更", "刪除獎品", "/delete", "名額必須是 1 以上的整數。"},
		},
		{
			page: "screen",
			data: ScreenView{
				// The draw screen renders without navigation or controls, and
				// without the gathering's name.
				Nav:    Nav{Hidden: true},
				Prizes: []StagedPrize{{Prize: model.Prize{ID: tid, Name: "三獎：保溫杯", Quantity: 10, Status: model.PrizeDrawing}}},
			},
			want:    []string{"抽獎進行中", "三獎：保溫杯", "名額 10 名"},
			notWant: []string{`<aside class="sidebar">`, `<header class="nav">`, `class="side-link`, "登出", "<form", "<button", "<a ", "年終尾牙", `class="draw-gathering"`},
		},
		{
			// 大屏簽到 QR 碼 掛在畫面角落，與抽獎內容各自獨立：沒有獎項
			// 在台上時它仍留在投影幕上。
			page: "screen",
			data: ScreenView{
				Nav:        Nav{Hidden: true},
				QRCode:     template.URL("data:image/png;base64,AAAA"),
				CheckinURL: "https://example.com/checkin/ABCD2345",
			},
			want: []string{
				`class="draw-qr"`,
				`data-checkin-url="https://example.com/checkin/ABCD2345"`,
				`src="data:image/png;base64,AAAA"`,
				"掃碼簽到",
			},
			notWant: []string{"抽獎進行中", `class="draw-prize"`},
		},
		{
			// With nothing being drawn the screen shows no draw content at
			// all — not even a placeholder line or the gathering's name —
			// only its backdrop.
			page: "screen",
			data: ScreenView{
				Nav: Nav{Hidden: true},
			},
			want:    []string{`class="draw-screen"`},
			notWant: []string{`<aside class="sidebar">`, `<header class="nav">`, "<form", "<button", "<a ", "抽獎進行中", "目前沒有進行中的抽獎", "年終尾牙"},
		},
		{
			// The draw control page drives its draw and group buttons
			// through the API: the body container names the state URL and
			// the script asks for the JSON answer instead of a redirect.
			// It also names the events stream and the version of the body
			// it was served, so the page follows the stage by itself.
			page: "draw",
			data: DrawControlView{
				Nav:       Nav{Hidden: true},
				Gathering: model.Gathering{ID: gid, Name: "年終尾牙", Status: model.GatheringDrawing},
				Prizes: []StagedPrize{{
					Prize: model.Prize{ID: tid, Name: "三獎：保溫杯", Quantity: 3, Status: model.PrizeDrawing},
					Pool:  []string{"王小明"},
				}},
				PoolSize: 1,
				Back:     "control",
				Version:  "abc123",
			},
			want: []string{
				`id="draw-ctl-body"`,
				`data-state-url="/gatherings/` + gid.String() + `/draw/state"`,
				`data-events-url="/gatherings/` + gid.String() + `/draw/events"`,
				`data-version="abc123"`,
				`data-refresh`,
				`headers: { Accept: 'application/json' }`,
				"三獎：保溫杯",
				"可抽賓客 1 位",
				`action="/gatherings/` + gid.String() + `/prizes/` + tid.String() + `/draw"`,
				`data-draw-form`,
				`name="back" value="control"`,
				// 控制頁沿用大屏的跑馬燈：候選名單隱藏清單、軌道由腳本鋪設。
				`class="draw-roll draw-ctl-roll" aria-hidden="true"`,
				`class="draw-guests" hidden`,
				// 抽出後先演大屏的中獎動畫，再換上 API 回傳的片段。
				`startRolls()`,
				// 換上新片段時跑馬燈接續原本的位置，切換群組不閃一下。
				`function rollPhases()`,
				`const phases = rollPhases();`,
				`track.style.animationDelay`,
				`newWinners(html)`,
				`apply(data.html, data.version, done)`,
				// 連上即時更新的串流，換上新內容前先比對版本，
				// 不重換自己剛換上的那一份。
				`new EventSource(eventsUrl)`,
				`source.addEventListener('state'`,
				`next.version === applied`,
				`tryApply(update)`,
				`winner.className = 'draw-roll-winner'`,
				`roll.classList.add('draw-roll-reveal')`,
				`roll.classList.add('draw-roll-spin')`,
				`<canvas id="draw-ctl-fireworks" class="draw-fireworks" aria-hidden="true" hidden`,
				`data-fireworks-scale="1"`,
				`data-fireworks-sparks="48"`,
				`data-fireworks-spark-scale="1"></canvas>`,
				// 換上新片段後名字飛進下方的中獎名單，落定才解除鎖定。
				`function flightsOf()`,
				`function landFlights(flights, done)`,
				`chip.classList.add('draw-winner-pending')`,
				`chip.classList.add('draw-winner-land')`,
				`flyer.className = flight.item.className + ' draw-winner-fly'`,
			},
			notWant: []string{`<aside class="sidebar">`, `<header class="nav">`, `class="side-link`},
		},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		r.Render(rec, http.StatusOK, tc.page, tc.data)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want %d", tc.page, rec.Code, http.StatusOK)
		}
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body missing %q", tc.page, want)
			}
		}
		for _, notWant := range tc.notWant {
			if strings.Contains(body, notWant) {
				t.Errorf("%s: body unexpectedly contains %q", tc.page, notWant)
			}
		}
	}
}

// 抽獎控制頁的內容區塊同時是 API 回傳的片段：只帶獎項與按鈕，
// 不含頁首、重新整理鈕或任何腳本。
func TestDrawControlBodyFragment(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	fragment, err := r.Fragment("draw", "draw-ctl-body", DrawControlView{
		Gathering: model.Gathering{ID: gid, Name: "年終尾牙", Status: model.GatheringDrawing},
		Prizes: []StagedPrize{{
			Prize:   model.Prize{ID: tid, Name: "三獎：保溫杯", Quantity: 3, Status: model.PrizeDrawing},
			Winners: []WinnerLabel{{Name: "王小明", Account: "WANG01"}},
			Pool:    []string{"李小美"},
		}},
		PoolSize: 1,
		Back:     "control",
	})
	if err != nil {
		t.Fatalf("Fragment: %v", err)
	}
	for _, want := range []string{
		"三獎：保溫杯",
		"已抽 1 / 3 名",
		"王小明",
		// 卡片帶著同一套跑馬燈結構：獎項 ID、軌道容器與候選名單。
		`data-prize-id="` + tid.String() + `"`,
		`class="draw-roll draw-ctl-roll" aria-hidden="true"`,
		`class="draw-guests" hidden`,
		">李小美<",
		`data-draw-form`,
		`data-slide`,
		`class="draw-ctl-slide-thumb"`,
		`name="back" value="control"`,
		"滑動抽出一位",
	} {
		if !strings.Contains(fragment, want) {
			t.Errorf("片段缺少 %q", want)
		}
	}
	for _, notWant := range []string{"draw-ctl-top", "重新整理", "<script", `id="draw-ctl-body"`, `<aside class="sidebar">`} {
		if strings.Contains(fragment, notWant) {
			t.Errorf("片段不應包含 %q", notWant)
		}
	}
}

// 編輯表單的內容區塊同時是 API 回傳的片段：只帶標題、訊息與表單，
// 不含容器、腳本或整頁外框，換上之後頁首與側邊欄都還在。
func TestGatheringFormBodyFragment(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	id := uuid.New()
	action := "/gatherings/" + id.String()
	view := GatheringFormView{
		Form:         GatheringForm{Name: "年終尾牙"},
		Action:       action,
		Title:        "編輯活動",
		SubmitLabel:  "儲存變更",
		DeleteAction: action + "/delete",
		Stay:         true,
		Saved:        true,
	}
	fragment, err := r.Fragment("gathering_form", "gathering-form-body", view)
	if err != nil {
		t.Fatalf("Fragment: %v", err)
	}
	for _, want := range []string{
		"已儲存。",
		`value="年終尾牙"`,
		`action="` + action + `"`,
		`data-stay="1"`,
		"儲存變更",
		`class="save-status"`,
		"刪除活動",
	} {
		if !strings.Contains(fragment, want) {
			t.Errorf("片段缺少 %q", want)
		}
	}
	for _, notWant := range []string{`id="gathering-form-body"`, "<script", `<aside class="sidebar">`, "登出"} {
		if strings.Contains(fragment, notWant) {
			t.Errorf("片段不應包含 %q", notWant)
		}
	}

	// 驗證失敗的片段只帶訊息，不宣稱存檔成功。
	view.Saved = false
	view.Error = "請輸入活動名稱。"
	fragment, err = r.Fragment("gathering_form", "gathering-form-body", view)
	if err != nil {
		t.Fatalf("Fragment: %v", err)
	}
	if !strings.Contains(fragment, "請輸入活動名稱。") {
		t.Errorf("片段缺少驗證訊息")
	}
	if strings.Contains(fragment, "已儲存") {
		t.Errorf("驗證失敗的片段不應顯示已儲存")
	}
}

// 獎品清單的內容區塊同時是 API 回傳的片段：只帶清單、橫幅與操作表單，
// 不含頁首、容器或任何腳本。
func TestPrizesBodyFragment(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	winner := model.Winner{ID: uuid.New(), PrizeID: tid, GuestName: "王小明"}
	fragment, err := r.Fragment("prizes", "prizes-body", PrizesView{
		Gathering:     model.Gathering{ID: gid, Name: "年終尾牙"},
		Prizes:        []model.Prize{{ID: tid, Name: "頭獎：iPhone 17", Quantity: 3, Position: 1, Status: model.PrizeDrawing}},
		Winners:       map[uuid.UUID][]model.Winner{tid: {winner}},
		TotalQuantity: 3,
		Error:         "沒有可抽的賓客：賓客須已簽到，且中獎後不會再列入抽獎。",
	})
	if err != nil {
		t.Fatalf("Fragment: %v", err)
	}
	for _, want := range []string{
		"共 1 個獎項",
		"總名額 3 名",
		"頭獎：iPhone 17",
		"沒有可抽的賓客：賓客須已簽到，且中獎後不會再列入抽獎。",
		"中獎名單",
		"王小明",
		`data-prizes-form`,
		`data-confirm=`,
		`action="/gatherings/` + gid.String() + `/prizes/` + tid.String() + `/draw"`,
	} {
		if !strings.Contains(fragment, want) {
			t.Errorf("片段缺少 %q", want)
		}
	}
	for _, notWant := range []string{"<script", `id="prizes-body"`, `data-state-url`, `<aside class="sidebar">`, "data-random-prizes"} {
		if strings.Contains(fragment, notWant) {
			t.Errorf("片段不應包含 %q", notWant)
		}
	}
}

// 跑馬燈保留候選名單與名額條件，初始頁面和 SSE 片段使用同一份模板。
func TestRenderScreenMarquee(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	cases := []struct {
		name     string
		guests   []string
		winners  []WinnerLabel
		wantRoll bool
	}{
		{name: "單一嘉賓", guests: []string{"王小明"}, wantRoll: true},
		{name: "多位嘉賓", guests: []string{"王小明", "李小美", "陳大同"}, wantRoll: true},
		{name: "姓名安全轉義", guests: []string{`<img src=x onerror=alert(1)>`}, wantRoll: true},
		{name: "候選名單為空"},
		{name: "名額已滿", guests: []string{"李小美"}, winners: []WinnerLabel{{Name: "王小明", Account: "WANG01"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prizes := []StagedPrize{{
				Prize:   model.Prize{Name: "頭獎", Quantity: 1, Status: model.PrizeDrawing},
				Winners: tc.winners,
				Pool:    tc.guests,
			}}
			fragment, err := r.Fragment("screen", "screen-status", ScreenStatusView{Prizes: prizes})
			if err != nil {
				t.Fatalf("Fragment: %v", err)
			}
			if got := strings.Contains(fragment, `class="draw-roll"`); got != tc.wantRoll {
				t.Errorf("跑馬燈存在 = %v，預期 %v", got, tc.wantRoll)
			}
			for _, name := range tc.guests {
				if !strings.Contains(fragment, "<li>"+template.HTMLEscapeString(name)+"</li>") {
					t.Errorf("候選名單缺少已轉義姓名 %q", name)
				}
			}

			rec := httptest.NewRecorder()
			r.Render(rec, http.StatusOK, "screen", ScreenView{Nav: Nav{Hidden: true}, Prizes: prizes})
			body := rec.Body.String()
			for _, want := range []string{
				`track.className = "draw-roll-track"`,
				`group.className = "draw-roll-group"`,
				`name.textContent = pool.children[i].textContent`,
				`track.appendChild(group.cloneNode(true))`,
				`--draw-marquee-duration`,
				`linear infinite`, `translateX(-50%)`,
				`prefers-reduced-motion: reduce`,
				"status.innerHTML = html;\n      startRolls(phases);",
				// 換片段前先量好跑馬燈位置，換上新名單後接著播，不跳回起點。
				"function rollPhases()",
				"var phases = rollPhases();",
				"track.style.animationDelay",
				`window.addEventListener("resize", function () {`,
				// 新中獎者先演出加速動畫，再原地揭曉名字。
				`data-prize-id="`,
				`window.requestAnimationFrame(frame)`,
				`winner.className = "draw-roll-winner"`,
				`fillWinner(winner, names)`,
				// 揭曉的帳號以較小字級放在姓名下方，供同名賓客辨識。
				`account.className = "draw-roll-winner-account"`,
				`pending = update.html`,
				`@keyframes draw-roll-win`,
				// 揭曉姓名才觸發煙花，獨立畫布不被 SSE 片段替換。
				`<canvas id="screen-fireworks" class="draw-fireworks" aria-hidden="true" hidden></canvas>`,
				`document.getElementById("screen-fireworks")`,
				"roll.appendChild(winner);\n        showFireworks(roll);",
				`!fireworks || !animated()`,
				`window.requestAnimationFrame(fireworksFrame)`,
				`window.cancelAnimationFrame(fireworksRAF)`,
				`window.addEventListener("pagehide", stopFireworks)`,
				`.draw-fireworks { display: none; }`,
				// 切換獎項時下台的卡片先退場，新上台的卡片再進場。
				`classList.add("draw-leave")`,
				`classList.add("draw-enter")`,
				`@keyframes draw-leave`,
				`@keyframes draw-enter`,
				// 揭曉的名字換上新片段後飛進得獎名單，落定才處理下一份。
				`function flightsOf()`,
				`function landFlights(flights, drift, done)`,
				// 內容變大變小時舞台與卡片以高度補間抻展，而不是瞬間跳尺寸。
				`function stageSize()`,
				`function stretch(spans, done)`,
				`stretch(spans, part)`,
				`var stretchTime = 620`,
				`chip.classList.add("draw-winner-pending")`,
				`chip.classList.add("draw-winner-land")`,
				`flyer.className = flight.item.className + " draw-winner-fly"`,
				`@keyframes draw-winner-land`,
				// 簽到 QR 開關有過場：出現浮入、收起先退場再換片段。
				`qr.classList.add("draw-qr-in")`,
				`leavingQR.classList.add("draw-qr-out")`,
				`@keyframes draw-qr-in`,
				`@keyframes draw-qr-out`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("跑馬燈頁面缺少 %q", want)
				}
			}
			for _, notWant := range []string{"draw-roll-tick", "rollTimer", "setInterval", `<img src=x onerror=alert(1)>`} {
				if strings.Contains(body, notWant) {
					t.Errorf("跑馬燈頁面不應包含 %q", notWant)
				}
			}
		})
	}
}

// 執行渲染後的腳本，驗證煙花揭曉接點、共用動畫、清理與降級；無 Node 時仍保留渲染斷言。
func TestRenderScreenFireworks(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未安裝 Node，略過煙花腳本行為測試")
	}
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "screen", ScreenView{Nav: Nav{Hidden: true}})
	const script = `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const html = require("node:fs").readFileSync(0, "utf8");
const source = Array.from(html.matchAll(/<script>([\s\S]*?)<\/script>/g))
  .map(match => match[1]).find(code => code.includes("function showFireworks("));
assert.ok(source, "渲染後缺少煙花腳本");
function boot(reduced = false, supported = true) {
  const raf = new Map(), events = {}, timers = [];
  let id = 0, fills = 0, now = 0;
  const ctx = {clearRect() {}, setTransform() {}, beginPath() {}, moveTo() {},
    lineTo() {}, stroke() {}, arc() {}, fill() { fills++; }};
  const canvas = {hidden: true, getContext: () => supported ? ctx : null};
  const status = {querySelectorAll: () => [], querySelector: () => null,
    getBoundingClientRect: () => ({width: 0, height: 0})};
  const document = {hidden: false, body: node(),
    getElementById: name => name === "screen-status" ? status : name === "screen-fireworks" ? canvas : null,
    querySelector: () => null,
    addEventListener: (name, callback) => { events[name] = callback; },
    createElement: tag => tag === "template" ? template() : node(),
    createTextNode: text => node(text)};
  // template 節點只需要讓換片段前的比對找得到 QR 卡：片段字串裡有沒有
  // class="draw-qr" 就是有沒有。
  function template() {
    const el = {innerHTML: "", content: {
      querySelector: sel => sel === ".draw-qr" && el.innerHTML.includes('class="draw-qr"') ? {} : null,
      querySelectorAll: () => []}};
    return el;
  }
  function node(text) {
    const el = {className: "", textContent: text || "", children: [], parentNode: null,
      appendChild(child) { this.children.push(child); child.parentNode = this; return child; },
      removeChild(child) {
        const i = this.children.indexOf(child);
        if (i >= 0) this.children.splice(i, 1);
        child.parentNode = null;
      }};
    return el;
  }
  // textOf renders a revealed node's text the way the browser reads it:
  // the name with the account right beneath it.
  function textOf(el) {
    if (el.children.length === 0) return el.textContent;
    return el.children.map(textOf).join("");
  }
  const window = {innerWidth: 1200, innerHeight: 800, devicePixelRatio: 3,
    performance: {now: () => now}, matchMedia: () => ({matches: reduced}),
    getComputedStyle: () => ({transform: "none"}),
    addEventListener: (name, callback) => { events[name] = callback; },
    requestAnimationFrame: callback => { raf.set(++id, callback); return id; },
    cancelAnimationFrame: key => raf.delete(key)};
  const sandbox = {window, document, setTimeout: (callback, delay) => timers.push({callback, delay})};
  vm.runInNewContext(source.replace('if (!window.EventSource) {',
    'globalThis.effects = {showFireworks, celebrate, landFlights, apply, count: () => sparks.length}; if (!window.EventSource) {'), sandbox);
  const roll = {classList: {remove() {}, add() {}}, querySelector: () => null,
    getBoundingClientRect: () => ({left: 100, top: 200, width: 500, height: 60}),
    appendChild(winner) { this.winner = winner; }};
  return {canvas, raf, events, document, status, body: document.body, roll, timers,
    effects: sandbox.effects, textOf,
    fills: () => fills,
    tick(time) {
      now = time;
      const [key, callback] = raf.entries().next().value;
      raf.delete(key);
      callback(time);
    }};
}
const screen = boot();
assert.equal(screen.raf.size, 0, "載入時不應播放煙花");
screen.effects.celebrate(screen.roll, [{name: "王小明", account: "WANG01"}], () => {});
assert.equal(screen.roll.winner.children[0].children[0].textContent, "王小明");
assert.equal(screen.roll.winner.children[0].children[1].className, "draw-roll-winner-account");
assert.equal(screen.roll.winner.children[0].children[1].textContent, "WANG01");
assert.equal(screen.textOf(screen.roll.winner), "王小明WANG01");
const noAccount = boot();
noAccount.effects.celebrate(noAccount.roll, [{name: "李小美", account: ""}], () => {});
assert.equal(noAccount.textOf(noAccount.roll.winner), "李小美", "舊紀錄沒有帳號就只顯示姓名");
assert.equal(screen.timers[0].delay, 3200, "保留原本揭曉停留時間");
assert.equal(screen.canvas.hidden, false);
assert.equal(screen.canvas.width, 2400, "像素倍率上限為兩倍");
assert.equal(screen.effects.count(), 144);
screen.tick(16);
assert.equal(screen.fills(), 48, "首波煙花在揭曉時播放");
screen.tick(400);
assert.equal(screen.fills(), 144, "第二波煙花延後播放");
screen.tick(800);
assert.equal(screen.fills(), 288, "第三波煙花延後播放");
screen.tick(3000);
assert.equal(screen.effects.count(), 0);
assert.equal(screen.canvas.hidden, true);
assert.equal(screen.raf.size, 0, "結束後不保留逐格動畫");
for (let i = 0; i < 10; i++) screen.effects.showFireworks(screen.roll);
assert.equal(screen.raf.size, 1, "多個獎項共用一條逐格動畫");
assert.equal(screen.effects.count(), 420, "限制同時播放的粒子數量");
screen.events.resize();
assert.equal(screen.raf.size, 0);
assert.equal(screen.canvas.hidden, true);
screen.effects.showFireworks(screen.roll);
screen.document.hidden = true;
screen.events.visibilitychange();
assert.equal(screen.effects.count(), 0);
assert.equal(screen.raf.size, 0);
screen.effects.showFireworks(screen.roll);
assert.equal(screen.raf.size, 0, "背景分頁不播放煙花");
screen.document.hidden = false;
screen.effects.showFireworks(screen.roll);
screen.events.pagehide();
assert.equal(screen.raf.size, 0);
const spinning = boot();
const track = {firstChild: {getBoundingClientRect: () => ({width: 500})}, style: {}};
spinning.roll.querySelector = () => track;
spinning.effects.celebrate(spinning.roll, [{name: "陳大同", account: "CHEN03"}], () => {});
spinning.tick(0);
spinning.tick(1200);
assert.equal(spinning.canvas.hidden, true, "跑馬燈加速時不提前播放煙花");
spinning.tick(2800);
assert.equal(spinning.textOf(spinning.roll.winner), "陳大同CHEN03");
assert.equal(spinning.canvas.hidden, false, "加速結束揭曉時播放煙花");
assert.equal(spinning.raf.size, 1);
for (const fallback of [boot(true), boot(false, false)]) {
  fallback.effects.celebrate(fallback.roll, [{name: "李小美", account: "LEE02"}], () => {});
  assert.equal(fallback.textOf(fallback.roll.winner), "李小美LEE02", "降級不影響揭曉姓名與帳號");
  assert.equal(fallback.canvas.hidden, true);
  assert.equal(fallback.raf.size, 0);
}
// 揭曉的名字在換上新片段後飛進得獎名單：落點獎牌先藏起來，替身從名稱
// 原本的位置飛到獎牌上，落地才彈出獎牌並放行下一份片段。
const flying = boot();
const classes = () => {
  const set = new Set();
  return {add: name => set.add(name), remove: name => set.delete(name),
    contains: name => set.has(name)};
};
const medal = {classList: classes(),
  getBoundingClientRect: () => ({left: 300, top: 620, width: 140, height: 72}),
  querySelector: () => ({textContent: "王小明"})};
flying.status.querySelector = () => ({querySelectorAll: () => [medal]});
const flights = [];
const flyer = {className: "", style: {},
  setAttribute() {},
  animate(keyframes, options) { flights.push({keyframes, options}); }};
const flight = {
  prizeId: "p1",
  item: {className: "draw-roll-winner-item", cloneNode: () => flyer,
    getBoundingClientRect: () => ({left: 500, top: 240, width: 220, height: 96})},
  name: {textContent: "王小明"},
  rect: {left: 500, top: 240, width: 220, height: 96},
  fontSize: "48px",
  prior: 0
};
let settled = 0;
flying.effects.landFlights([flight], 0, () => { settled++; });
assert.equal(medal.classList.contains("draw-winner-pending"), true, "落點獎牌先藏起來");
assert.equal(flying.body.children[0], flyer, "替身掛在片段之外");
assert.equal(flyer.className, "draw-roll-winner-item draw-winner-fly");
assert.equal(flyer.style.left, "500px");
assert.equal(flyer.style.top, "240px");
assert.equal(flyer.style.fontSize, "48px");
assert.equal(flights.length, 1, "替身以一段動畫飛向獎牌");
assert.equal(flights[0].keyframes[0].opacity, 1);
assert.equal(flights[0].keyframes[1].transform, "translate(-240px, 368px) scale(0.75)");
assert.equal(settled, 0, "飛行結束前不放行下一份片段");
flying.timers[0].callback();
assert.equal(settled, 1, "落地後才處理下一份片段");
assert.equal(medal.classList.contains("draw-winner-pending"), false);
assert.equal(medal.classList.contains("draw-winner-land"), true, "落地後獎牌再彈出");
assert.equal(flying.body.children.length, 0, "落地後移除替身");
// 舞台高度補間會讓整塊上下移動，落點要一起修正，否則飛到舊位置。
flights.length = 0;
flying.timers.length = 0;
flying.effects.landFlights([flight], 24, () => { settled++; });
assert.equal(flights[0].keyframes[1].transform, "translate(-240px, 392px) scale(0.75)",
  "舞台補間移動時落點一起修正");
flying.timers[0].callback();
// 簽到 QR 的開關有過場：出現時加上 draw-qr-in 浮入；收起時先加上
// draw-qr-out，等退場動畫走完才換上沒有 QR 的片段，不會瞬間冒出或消失。
const qrToggle = boot();
qrToggle.status.innerHTML = "";
let qrIn = 0, qrOut = 0;
const qrCard = {classList: {add: name => {
  if (name === "draw-qr-in") qrIn++;
  else if (name === "draw-qr-out") qrOut++;
}, remove() {}}};
qrToggle.status.querySelector = sel =>
  sel === ".draw-qr" && qrToggle.status.innerHTML.includes('class="draw-qr"') ? qrCard : null;
const withQR = '<div class="draw-qr" data-checkin-url="https://example.com/checkin/ABC"><img src="data:image/png;base64,AAAA"></div>';
const withoutQR = '<div class="draw-bg"></div>';
qrToggle.effects.apply(withQR);
assert.equal(qrToggle.status.innerHTML, withQR);
assert.equal(qrIn, 1, "QR 出現時浮入");
assert.equal(qrOut, 0);
const mark = qrToggle.timers.length;
qrToggle.effects.apply(withoutQR);
assert.equal(qrOut, 1, "QR 收起時先播退場動畫");
assert.equal(qrToggle.status.innerHTML, withQR, "退場動畫走完前不換上片段");
assert.equal(qrToggle.timers[mark].delay, 300, "退場動畫 300ms");
qrToggle.timers[mark].callback();
assert.equal(qrToggle.status.innerHTML, withoutQR, "退場後才換上沒有 QR 的片段");
`
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(rec.Body.String())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("煙花腳本測試失敗：%v\n%s", err, output)
	}
}

// 換上片段時跑馬燈接續原本的位置：切換群組換了名單，跑馬燈不會跳回
// 起點閃一下。大屏與抽獎控制頁共用同一套標記，兩邊的腳本各驗一次。
func TestMarqueeKeepsItsPhase(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未安裝 Node，略過跑馬燈接續位置的行為測試")
	}
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		page string
		view any
		swap string
	}{
		{
			name: "大屏",
			page: "screen",
			view: ScreenView{Nav: Nav{Hidden: true}},
			swap: "status.innerHTML = html;",
		},
		{
			name: "抽獎控制頁",
			page: "draw",
			view: DrawControlView{
				Nav:       Nav{Hidden: true},
				Gathering: model.Gathering{ID: gid, Name: "年終尾牙", Status: model.GatheringDrawing},
				Prizes: []StagedPrize{{
					Prize: model.Prize{ID: tid, Name: "三獎：保溫杯", Quantity: 3, Status: model.PrizeDrawing},
					Pool:  []string{"王小明"},
				}},
				PoolSize: 1,
				Version:  "abc123",
			},
			swap: "body.innerHTML = html;",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.Render(rec, http.StatusOK, tc.page, tc.view)
			body := rec.Body.String()
			// 位置要在片段換上之前量好，換上後同一個位移接著播。
			phases := strings.Index(body, "phases = rollPhases();")
			swap := strings.Index(body, tc.swap)
			if phases < 0 || swap < 0 || phases > swap {
				t.Fatalf("rollPhases 應在換上片段前呼叫（phases=%d, swap=%d）", phases, swap)
			}
			if !strings.Contains(body, "track.style.animationDelay") {
				t.Errorf("腳本沒有把量到的位置套回新軌道")
			}
			cmd := exec.Command(node, "-e", marqueePhaseScript)
			cmd.Stdin = strings.NewReader(body)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("跑馬燈接續位置測試失敗：%v\n%s", err, output)
			}
		})
	}
}

// marqueePhaseScript drives the page's own rollPhases/startRolls in a stub DOM:
// a track that has travelled 250px over a 400px lap must hand its phase to the
// rebuilt track as a negative animation delay, so the names change without the
// marquee snapping back to its start.
const marqueePhaseScript = `
const assert = require('node:assert/strict');
const vm = require('node:vm');
const html = require('node:fs').readFileSync(0, 'utf8');
const source = Array.from(html.matchAll(/<script>([\s\S]*?)<\/script>/g))
  .map((match) => match[1]).find((code) => code.includes('function rollPhases('));
assert.ok(source, '渲染後缺少 rollPhases 腳本');
function node(props) {
  const el = Object.assign({
    className: '', textContent: '', children: [], parentNode: null, clientWidth: 0, dataset: {},
    querySelector: () => null, querySelectorAll: () => [],
    getBoundingClientRect: () => ({width: 200, height: 40, left: 0, top: 0}),
    appendChild(child) { el.children.push(child); child.parentNode = el; return child; },
    removeChild(child) { const i = el.children.indexOf(child); if (i >= 0) el.children.splice(i, 1); },
    classList: {add() {}, remove() {}, contains: () => false}, addEventListener() {},
    getAttribute: () => null, cloneNode() { const copy = node({className: el.className, textContent: el.textContent}); copy.children = el.children.slice(); return copy; },
  }, props || {});
  if (!el.style) el.style = {setProperty(name, value) { el.style[name] = value; }};
  return el;
}
function boot() {
  const oldTrack = node();
  oldTrack.firstChild = node();
  oldTrack.firstChild.getBoundingClientRect = () => ({width: 400});
  const pool = node();
  pool.children = [node({textContent: '王小明'}), node({textContent: '李小美'})];
  const roll = node();
  const card = node({dataset: {prizeId: 'p1'}});
  roll.parentNode = card;
  card.querySelector = (sel) => sel === '.draw-guests' ? pool : sel === '.draw-roll-track' ? oldTrack : null;
  let rolls = false;
  const root = node();
  root.querySelectorAll = (sel) => sel.indexOf('[data-prize-id]') >= 0 ? [card]
    : sel === '.draw-roll' && rolls ? [roll] : [];
  const fireworks = node({hidden: true, getContext: () => null});
  const document = {
    hidden: false, body: node(),
    getElementById: (id) => id === 'screen-status' || id === 'draw-ctl-body' ? root
      : id === 'screen-fireworks' || id === 'draw-ctl-fireworks' ? fireworks : null,
    querySelector: () => node(),
    createElement: () => node(), createTextNode: (text) => node({textContent: text}),
    addEventListener() {},
  };
  const window = {
    innerWidth: 1200, innerHeight: 800, devicePixelRatio: 2,
    performance: {now: () => 0}, matchMedia: () => ({matches: false}),
    getComputedStyle: (el) => ({transform: el === oldTrack ? 'matrix(1, 0, 0, 1, -250, 0)' : 'none'}),
    addEventListener() {}, requestAnimationFrame: () => 1, cancelAnimationFrame() {},
  };
  class DOMMatrixReadOnly {
    constructor(value) {
      const match = /matrix\(([^)]*)\)/.exec(value || '');
      const parts = match ? match[1].split(',').map(Number) : [];
      this.m41 = parts[4] || 0;
    }
  }
  window.DOMMatrixReadOnly = DOMMatrixReadOnly;
  const sandbox = {window, document, DOMMatrixReadOnly, setTimeout: () => 0, clearTimeout() {}};
  vm.runInNewContext(source.replace(/if \(!?window\.EventSource[^{]*\{/,
    (line) => 'globalThis.effects = {rollPhases, startRolls, trackPhase};\n' + line), sandbox);
  return {root, roll, oldTrack, effects: sandbox.effects, showRolls() { rolls = true; }};
}
const page = boot();
page.showRolls();
const phases = JSON.parse(JSON.stringify(page.effects.rollPhases()));
assert.deepEqual(phases, {p1: {offset: 250, lap: 400}}, '換片段前先量好跑馬燈的位置');
page.effects.startRolls(phases);
const track = page.roll.children[0];
assert.equal(track.className, 'draw-roll-track');
assert.equal(track.style['--draw-marquee-duration'], '2s');
assert.equal(track.style.animationDelay, '-0.5s', '新名單從同一個位移接著播，不跳回起點');
const fresh = boot();
fresh.showRolls();
fresh.effects.startRolls();
assert.equal(fresh.roll.children[0].style.animationDelay, undefined, '首次鋪軌道仍從頭播');
const spun = boot();
spun.oldTrack.style.animation = 'none';
assert.equal(spun.effects.trackPhase(spun.oldTrack), null, '加速中的軌道沒有可接續的位置');
`

// 內容換上時舞台與卡片以高度補間抻展，而不是瞬間跳到新尺寸；
// 沒有尺寸變化或偏好減少動態時直接換上，不演動畫。
func TestRenderScreenStretch(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未安裝 Node，略過抻展腳本行為測試")
	}
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "screen", ScreenView{Nav: Nav{Hidden: true}, Prizes: []StagedPrize{{
		Prize: model.Prize{Name: "頭獎", Quantity: 1, Status: model.PrizeDrawing},
		Pool:  []string{"王小明"},
	}}})
	const script = `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const html = require("node:fs").readFileSync(0, "utf8");
const source = Array.from(html.matchAll(/<script>([\s\S]*?)<\/script>/g))
  .map(match => match[1]).find(code => code.includes("function stretch("));
assert.ok(source, "渲染後缺少抻展腳本");
// boot 以可控的版面高度模擬換上片段前後：innerHTML 一換，量到的高度就變。
function boot(reduced = false, grown = true) {
  const animations = [];
  const classes = () => {
    const set = new Set();
    return {add: name => set.add(name), remove: name => set.delete(name),
      contains: name => set.has(name)};
  };
  const before = {height: 200, cards: {p1: 100}};
  const after = grown ? {height: 500, cards: {p1: 300}} : {height: 200, cards: {p1: 100}};
  let live = before;
  function animate(keyframes, options) {
    // 補間的 finished 以同步 thenable 代替 Promise：斷言不必等 microtask。
    const record = {keyframes, options};
    record.finished = {then(resolve) { record.resolve = resolve; }};
    animations.push(record);
    return record;
  }
  const card = {dataset: {prizeId: "p1"}, style: {}, classList: classes(), animate,
    getBoundingClientRect: () => ({height: live.cards.p1, width: 360, left: 0, top: 0}),
    querySelector: () => null,
    querySelectorAll: () => []};
  const status = {style: {}, classList: classes(), animate,
    querySelectorAll: selector => selector === ".draw-prize[data-prize-id]" ? [card] : [],
    querySelector: () => null,
    getBoundingClientRect: () => ({height: live.height})};
  Object.defineProperty(status, "innerHTML", {
    get: () => "",
    set: () => { live = after; }
  });
  const document = {hidden: false,
    getElementById: name => name === "screen-status" ? status : null,
    querySelector: () => null,
    addEventListener: () => {}};
  const window = {innerWidth: 1200, innerHeight: 800,
    matchMedia: () => ({matches: reduced}),
    addEventListener: () => {},
    setTimeout: (callback, delay) => setTimeout(callback, delay)};
  const sandbox = {window, document, setTimeout: () => 0, console};
  vm.runInNewContext(source.replace("if (!window.EventSource) {",
    "globalThis.effects = {swap, stretch, stageSize}; if (!window.EventSource) {"), sandbox);
  return {status, card, animations, effects: sandbox.effects};
}
const page = boot();
let done = 0;
page.effects.swap("<p>x</p>", {}, false, () => { done++; });
assert.equal(page.status.style.height, "200px", "換上後先把區塊固定在舊高度");
assert.equal(page.card.style.height, "100px", "留在台上的卡片也從舊高度開始");
assert.equal(page.animations.length, 2, "區塊與卡片各補間一次");
// 沙箱裡的物件有自己的原型，比對鍵框用序列化後的內容。
assert.equal(JSON.stringify(page.animations[0].keyframes),
  JSON.stringify([{height: "200px"}, {height: "500px"}]), "區塊長到新內容需要的高度");
assert.equal(JSON.stringify(page.animations[1].keyframes),
  JSON.stringify([{height: "100px"}, {height: "300px"}]), "卡片同樣抻展");
assert.equal(page.animations[0].options.duration, 620);
assert.equal(done, 0, "補間結束前不放行下一份片段");
page.animations[0].resolve();
assert.equal(done, 0, "還有一張卡片在補間");
page.animations[1].resolve();
assert.equal(done, 1, "全部補間結束才放行下一份片段");
assert.equal(page.status.style.height, "", "補間結束後高度回到 auto");
assert.equal(page.card.style.height, "", "卡片高度也回到 auto");
const calm = boot(true);
let calmDone = 0;
calm.effects.swap("<p>x</p>", {}, false, () => { calmDone++; });
assert.equal(calm.animations.length, 0, "偏好減少動態時不演補間");
assert.equal(calmDone, 1);
assert.ok(!calm.status.style.height, "不演補間就不會留下固定高度");
const same = boot(false, false);
let sameDone = 0;
same.effects.swap("<p>x</p>", {}, false, () => { sameDone++; });
assert.equal(same.animations.length, 0, "尺寸沒變就不補間");
assert.equal(sameDone, 1);
`
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(rec.Body.String())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("抻展腳本測試失敗：%v\n%s", err, output)
	}
}

// 隨機下一份上台的獎項：卡片帶著 nonce 與還沒抽的獎項名稱，進場後名稱
// 在候選之間快轉，停下來才落在抽中的那一份；同一個 nonce 只演一次，
// 已有中獎者或不是隨機挑的卡片不演。無 Node 時略過。
func TestRenderScreenRandomReveal(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未安裝 Node，略過隨機挑獎腳本行為測試")
	}
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "screen", ScreenView{Nav: Nav{Hidden: true}, Prizes: []StagedPrize{{
		Prize:       model.Prize{Name: "二獎：耳機", Quantity: 1, Status: model.PrizeDrawing, RandomToken: "tok"},
		Pool:        []string{"王小明"},
		RandomNames: []string{"三獎：保溫杯", "頭獎：iPhone"},
	}}})
	const script = `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const html = require("node:fs").readFileSync(0, "utf8");
const source = Array.from(html.matchAll(/<script>([\s\S]*?)<\/script>/g))
  .map(match => match[1]).find(code => code.includes("function revealRandomPrize("));
assert.ok(source, "渲染後缺少隨機挑獎腳本");
// boot 以假節點與可控時鐘跑一次換上：逐幀迴圈留在陣列裡，由測試推進，
// 不必真的等一秒多。
function boot(options) {
  const opts = options || {};
  const token = opts.token === undefined ? "tok" : opts.token;
  let clock = 0;
  const frames = [], timeouts = [];
  const classes = () => {
    const set = new Set();
    return {add: name => set.add(name), remove: name => set.delete(name),
      contains: name => set.has(name)};
  };
  const name = {textContent: "二獎：耳機"};
  const list = {children: [{textContent: "三獎：保溫杯"}, {textContent: "頭獎：iPhone"}]};
  const card = {
    dataset: token ? {prizeId: "p1", randomToken: token} : {prizeId: "p1"},
    style: {}, classList: classes(),
    animate: () => ({finished: null}),
    getBoundingClientRect: () => ({height: 200, width: 360, left: 0, top: 0}),
    querySelector: sel => sel === ".draw-prize-name" ? name
      : sel === ".draw-random-names" ? list
      : sel === ".draw-winner" ? (opts.winners ? {} : null)
      : null,
    querySelectorAll: () => []
  };
  const status = {style: {}, classList: classes(),
    animate: () => ({finished: null}),
    querySelectorAll: sel => {
      if (sel === ".draw-prize[data-prize-id]") return [card];
      if (sel === ".draw-prize[data-random-token]") return token ? [card] : [];
      return [];
    },
    querySelector: () => null,
    getBoundingClientRect: () => ({height: 300})};
  Object.defineProperty(status, "innerHTML", {get: () => "", set: () => {}});
  const document = {hidden: false,
    getElementById: id => id === "screen-status" ? status : null,
    querySelector: () => null,
    addEventListener: () => {},
    createElement: () => ({innerHTML: "", content: {querySelector: () => null, querySelectorAll: () => []}})};
  const window = {innerWidth: 1200, innerHeight: 800,
    matchMedia: () => ({matches: !!opts.reduced}),
    getComputedStyle: () => ({transform: "none", fontSize: "16px"}),
    addEventListener: () => {},
    requestAnimationFrame: callback => { frames.push(callback); return frames.length; },
    setTimeout: callback => { timeouts.push(callback); return timeouts.length; }};
  const sandbox = {window, document, console, performance: {now: () => clock},
    setTimeout: (callback) => { timeouts.push(callback); return timeouts.length; }};
  vm.runInNewContext(source.replace("if (!window.EventSource) {",
    "globalThis.effects = {swap}; if (!window.EventSource) {"), sandbox);
  return {card, name, frames, timeouts, effects: sandbox.effects,
    frame(now) {
      clock = now;
      const callback = frames.shift();
      assert.ok(callback, "迴圈應該還在逐幀推進");
      callback(now);
    }};
}
// 隨機挑中的卡片：換上後開始快轉，時鐘走過 1.2 秒才落定在中獎的那一份。
const page = boot();
page.effects.swap("<p>x</p>", {}, false, () => {});
assert.equal(page.frames.length, 1, "換上隨機挑中的卡片要開始快轉");
assert.equal(page.card.classList.contains("draw-random-roll"), true, "快轉期間的名稱只佔一行");
const seen = [];
for (const now of [100, 200, 300, 400]) {
  page.frame(now);
  seen.push(page.name.textContent);
}
assert.deepEqual(seen, ["三獎：保溫杯", "頭獎：iPhone", "三獎：保溫杯", "頭獎：iPhone"],
  "名稱在還沒抽的獎項之間輪播");
assert.equal(page.name.textContent === "二獎：耳機", false, "落定前不顯示抽中的獎項");
page.frame(1300);
assert.equal(page.name.textContent, "二獎：耳機", "落定後停在抽中的獎項");
assert.equal(page.card.classList.contains("draw-random-roll"), false, "落定後恢復正常排版");
assert.equal(page.card.classList.contains("draw-random-settle"), true, "落定時放大回來");
assert.equal(page.frames.length, 0, "落定後停止快轉");
assert.equal(page.timeouts.length, 1, "落定動畫自己有計時器收尾");
page.timeouts[0]();
assert.equal(page.card.classList.contains("draw-random-settle"), false, "收尾後移除落定標記");
// 同一個 nonce 的後續推送（例如候選賓客變動）不重播。
page.effects.swap("<p>x</p>", {}, false, () => {});
assert.equal(page.frames.length, 0, "同一個 nonce 不重播快轉");
// 不是隨機挑的卡片與已經有中獎者的卡片都不演。
const hand = boot({token: null});
hand.effects.swap("<p>x</p>", {}, false, () => {});
assert.equal(hand.frames.length, 0, "手動切換的卡片不演挑獎");
const won = boot({winners: true});
won.effects.swap("<p>x</p>", {}, false, () => {});
assert.equal(won.frames.length, 0, "已有中獎者的卡片不重演挑獎");
// 偏好減少動態時不演：卡片直接顯示抽中的獎項。
const calm = boot({reduced: true});
calm.effects.swap("<p>x</p>", {}, false, () => {});
assert.equal(calm.frames.length, 0, "偏好減少動態時不快轉");
assert.equal(calm.card.classList.contains("draw-random-roll"), false);
`
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(rec.Body.String())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("隨機挑獎腳本測試失敗：%v\n%s", err, output)
	}
}

// 執行控制頁腳本，驗證即時推送：重複的版本不重換內容、新版本才換上、
// 壞掉的資料忽略、沒有版本的舊快取頁照樣接受第一份推送；無 Node 時略過。
func TestRenderDrawControlStream(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未安裝 Node，略過即時更新腳本行為測試")
	}
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "draw", DrawControlView{
		Nav:       Nav{Hidden: true},
		Gathering: model.Gathering{ID: gid, Name: "年終尾牙", Status: model.GatheringDrawing},
		Back:      "control",
		Version:   "v1",
	})
	const script = `const assert = require("node:assert/strict");
const vm = require("node:vm");
const html = require("node:fs").readFileSync(0, "utf8");
const source = Array.from(html.matchAll(/<script>([\s\S]*?)<\/script>/g))
  .map(m => m[1]).find(code => code.includes("new EventSource(eventsUrl)"));
assert.ok(source, "渲染後缺少即時更新腳本");

function boot(version) {
  const writes = [];
  let markup = '<p id="initial">initial</p>';
  const body = {
    dataset: { stateUrl: "/g/1/draw/state", eventsUrl: "/g/1/draw/events", version },
    classList: { add() {} },
    addEventListener() {},
    querySelectorAll: () => [],
    querySelector: () => null,
    get innerHTML() { return markup; },
    set innerHTML(value) { markup = value; writes.push(value); },
  };
  const refresh = { disabled: false, addEventListener() {} };
  const canvas = { hidden: true, dataset: {}, getContext: () => null };
  const document = {
    hidden: false,
    getElementById: name => name === "draw-ctl-body" ? body : name === "draw-ctl-fireworks" ? canvas : null,
    querySelector: selector => selector === "[data-refresh]" ? refresh : null,
    createElement: tag => tag === "template" ? { content: { querySelectorAll: () => [] } } : {},
    addEventListener() {},
  };
  const sources = [];
  class EventSourceStub {
    constructor(url) { this.url = url; this.handlers = {}; sources.push(this); }
    addEventListener(name, callback) { (this.handlers[name] = this.handlers[name] || []).push(callback); }
    emit(name, payload) { (this.handlers[name] || []).forEach(cb => cb({ data: payload })); }
  }
  const window = {
    EventSource: EventSourceStub,
    matchMedia: () => ({ matches: false }),
    addEventListener() {},
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
    performance: { now: () => 0 },
    getComputedStyle: () => ({ transform: "none" }),
    innerWidth: 400, innerHeight: 800, devicePixelRatio: 1,
  };
  vm.runInNewContext(source, {
    window, document, EventSource: EventSourceStub,
    setTimeout: () => 0,
    requestAnimationFrame: () => 1,
    cancelAnimationFrame() {},
    performance: { now: () => 0 },
  });
  return { body, writes, sources, emit(version, markup) { sources[0].emit("state", JSON.stringify({ html: markup, version })); } };
}

const page = boot("v1");
assert.equal(page.sources.length, 1);
assert.equal(page.sources[0].url, "/g/1/draw/events");

page.emit("v1", "<p>same</p>");
assert.equal(page.writes.length, 0, "重複的版本不應重換內容");

page.emit("v2", "<p>new tier</p>");
assert.equal(page.writes.length, 1, "新版本要換上新內容");
assert.equal(page.body.innerHTML, "<p>new tier</p>");

page.emit("v2", "<p>again</p>");
assert.equal(page.writes.length, 1, "同一版本不重換");

page.emit("v3", "<p>third</p>");
assert.equal(page.writes.length, 2);

page.sources[0].emit("state", "not json");
assert.equal(page.writes.length, 2, "壞掉的資料要忽略");

const legacy = boot("");
assert.equal(legacy.body.dataset.version, "");
legacy.emit("v9", "<p>legacy</p>");
assert.equal(legacy.writes.length, 1, "舊快取頁照樣接受第一份推送");

const stale = boot("v1");
stale.emit("v4", "<p>fresh</p>");
assert.equal(stale.writes.length, 1);
console.log("ALL OK");
`
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(rec.Body.String())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("即時更新腳本測試失敗：%v\n%s", err, output)
	}
}

// int64ptr and strptr seed a gift's optional amount and description
// columns in the view fixtures above.
func int64ptr(v int64) *int64 { return &v }

func strptr(s string) *string { return &s }

// timePtr seeds a check-in time in the view fixtures above.
func timePtr(t time.Time) *time.Time { return &t }

func TestCommaInt(t *testing.T) {
	cases := []struct {
		in   int64
		want string
	}{
		{0, "0"},
		{600, "600"},
		{6000, "6,000"},
		{12000, "12,000"},
		{1234567, "1,234,567"},
		{-12000, "-12,000"},
	}
	for _, tc := range cases {
		if got := commaInt(tc.in); got != tc.want {
			t.Errorf("commaInt(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// 群組頁面直接執行完整模板，避免 Render 忽略模板錯誤造成截斷。
func TestGuestGroupTemplates(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	nav := Nav{SignedIn: true, Label: "主辦方", GatheringID: gid, GatheringName: "婚宴", Active: "groups"}
	base := "/gatherings/" + gid.String() + "/groups"
	item := base + "/" + tid.String()
	guestID := uuid.New()
	cases := []struct {
		page string
		data any
		want []string
		omit []string
	}{
		{"groups", GuestGroupsView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "婚宴"}},
			[]string{"還沒有任何群組", base + "/new"}, nil},
		{"groups", GuestGroupsView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "婚宴"},
			Groups: []GuestGroupSummary{{Group: model.GuestGroup{ID: tid, Name: "公司同事"}, MemberCount: 2}}},
			[]string{"共 1 個群組", "2 位成員", item + "/members", item + "/delete"}, nil},
		{"group_form", GuestGroupFormView{Nav: nav, GatheringID: gid, Title: "新增群組", SubmitLabel: "新增群組", Action: base},
			[]string{"新增群組", `action="` + base + `"`, `maxlength="255"`}, []string{"刪除群組"}},
		{"group_form", GuestGroupFormView{Nav: nav, GatheringID: gid, Title: "編輯群組", SubmitLabel: "儲存變更", Action: item,
			Name: `<script>alert("x")</script>`, DeleteAction: item + "/delete", MembersAction: item + "/members", Error: "這場活動已有同名群組。"},
			[]string{"編輯群組", "儲存變更", "刪除群組", item + "/members", "這場活動已有同名群組。", "&lt;script&gt;"}, []string{`<script>alert("x")</script>`}},
		{"group_members", GuestGroupMembersView{Nav: nav, Gathering: model.Gathering{ID: gid}, Group: model.GuestGroup{ID: tid, Name: "同事"}, Action: item + "/members", Saved: true, MemberCount: 1,
			Guests: []GuestGroupChoice{{Guest: model.Guest{ID: guestID, Name: "王小明", Account: "WANG", Password: "secret"}, Selected: true},
				{Guest: model.Guest{ID: uuid.New(), Name: "李小美", Account: "LEE"}}}},
			[]string{`value="` + guestID.String() + `" checked`, "李小美", `name="guest_ids"`, "成員名單已儲存", "儲存成員", "帳號 WANG"}, []string{"secret"}},
		{"group_members", GuestGroupMembersView{Nav: nav, Gathering: model.Gathering{ID: gid}, Group: model.GuestGroup{ID: tid}},
			[]string{"還沒有任何賓客", "/guests/new", "返回群組列表"}, []string{`name="guest_ids"`}},
	}
	for _, tc := range cases {
		t.Run(tc.page, func(t *testing.T) {
			var body strings.Builder
			if err := r.templates[tc.page].ExecuteTemplate(&body, "layout.html", tc.data); err != nil {
				t.Fatal(err)
			}
			for _, want := range append(tc.want, `class="side-link active" href="`+base+`"`, "</html>") {
				if !strings.Contains(body.String(), want) {
					t.Errorf("模板缺少 %q", want)
				}
			}
			for _, omit := range tc.omit {
				if strings.Contains(body.String(), omit) {
					t.Errorf("模板不應包含 %q", omit)
				}
			}
		})
	}
}

// TestFeaturePagesSidebarLinks renders every feature page with the
// gathering's sidebar context and checks the sidebar links to every
// section, so each page can reach the whole feature set without
// returning to the gathering list, with its own section highlighted.
func TestFeaturePagesSidebarLinks(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	nav := Nav{SignedIn: true, Label: "王小明", GatheringID: gid, GatheringName: "年終尾牙"}
	for _, page := range []string{"images", "tables", "guests", "groups", "seating", "gifts", "prizes", "testdata"} {
		nav.Active = page
		var data any
		switch page {
		case "images":
			data = GatheringImagesView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		case "tables":
			data = TablesView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		case "guests":
			data = GuestsView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		case "groups":
			data = GuestGroupsView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		case "seating":
			data = SeatingView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		case "gifts":
			data = GiftsView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		case "prizes":
			data = PrizesView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		case "testdata":
			data = TestDataView{Nav: nav, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}}
		}
		rec := httptest.NewRecorder()
		r.Render(rec, http.StatusOK, page, data)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want %d", page, rec.Code, http.StatusOK)
		}
		body := rec.Body.String()
		for _, sec := range []string{"edit", "images", "tables", "guests", "groups", "seating", "gifts", "prizes", "testdata"} {
			want := `href="/gatherings/` + gid.String() + `/` + sec + `"`
			if !strings.Contains(body, want) {
				t.Errorf("%s page sidebar missing %q link", page, want)
			}
		}
		active := `class="side-link active" href="/gatherings/` + gid.String() + `/` + page + `"`
		if !strings.Contains(body, active) {
			t.Errorf("%s page sidebar does not highlight its own section link %q", page, active)
		}
	}
}

func TestFormatDatetimeLocal(t *testing.T) {
	if got := FormatDatetimeLocal(nil); got != "" {
		t.Errorf("FormatDatetimeLocal(nil) = %q, want empty", got)
	}
	in := "2026-12-24T18:00"
	ts, err := time.ParseInLocation(DatetimeLocalLayout, in, time.Local)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	if got := FormatDatetimeLocal(&ts); got != in {
		t.Errorf("FormatDatetimeLocal round-trip = %q, want %q", got, in)
	}
}

// 簽到時間以活動的時區呈現：與「今天」同一日只顯示時刻，跨日連日期
// 一起顯示——而「今天」也以該時區判斷，不是伺服器的本地時區。
func TestCheckinTimeIn(t *testing.T) {
	// 台北 2026-11-03 23:30，此時東京已是 11-04 00:30。
	now := time.Date(2026, 11, 3, 15, 30, 0, 0, time.UTC)
	at := func(s string) *time.Time {
		t.Helper()
		ts, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
		if err != nil {
			t.Fatalf("parse %q: %v", s, err)
		}
		return &ts
	}
	cases := []struct {
		name string
		ts   *time.Time
		zone string
		want string
	}{
		{"nil keeps the guest unchecked", nil, "Asia/Taipei", ""},
		{"same day renders clock time only", at("2026-11-03 01:00"), "Asia/Taipei", "09:00"},
		{"earlier date renders date and clock time", at("2026-11-02 15:58"), "Asia/Taipei", "2026-11-02 23:58"},
		{"later date renders date and clock time", at("2026-11-03 16:12"), "Asia/Taipei", "2026-11-04 00:12"},
		// 同一瞬間，在活動時區已是前一天：日期必須一併顯示。
		{"same day is judged in the gathering's zone", at("2026-11-03 02:00"), "Asia/Tokyo", "2026-11-03 11:00"},
	}
	for _, tc := range cases {
		if got := checkinTimeInAt(tc.ts, tc.zone, now); got != tc.want {
			t.Errorf("%s: checkinTimeInAt = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestLayoutDarkMode proves the shared shell really switches: every page
// renders layout.html, so the palette, the three-state switch and the stored
// choice have to be present there once — and no page may reintroduce a
// hardcoded light tint that would stay white in a dark window.
func TestLayoutDarkMode(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	// One page per shell: the anonymous top bar, the signed-in sidebar, and
	// the two hidden-nav pages that bring their own header (landing 與抽獎控制).
	cases := []struct {
		page string
		data any
	}{
		{"login", LoginView{}},
		{"gatherings", GatheringsView{Nav: Nav{SignedIn: true, Label: "王小明"}}},
		{"landing", LandingView{Nav: Nav{Hidden: true}}},
		{"draw", DrawControlView{Nav: Nav{Hidden: true}, Gathering: model.Gathering{ID: gid, Name: "年終尾牙", Status: model.GatheringDrawing}}},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		r.Render(rec, http.StatusOK, tc.page, tc.data)
		body := rec.Body.String()
		for _, want := range []string{
			"@media (prefers-color-scheme: dark)",
			`<meta name="color-scheme" content="light dark">`,
			`:root[data-theme="dark"]`,
			`localStorage.getItem("gatherings-theme")`,
			`document.querySelectorAll("[data-theme-toggle]")`,
			`data-theme-toggle`,
			`data-theme-toggle aria-label`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body missing %q", tc.page, want)
			}
		}
		// 淡底與淡色描邊只能透過變數使用：把 --var: value; 的宣告拿掉之後，
		// 樣式裡不得再出現這些淺色色碼，否則深色模式下就留著一塊白。
		declarations := cssTokenRe.ReplaceAllString(body, "")
		for _, tint := range []string{"#eef2ff", "#c7d2fe", "#ecfdf5", "#bbf7d0", "#f0fdf4", "#fecaca"} {
			if strings.Contains(declarations, tint) {
				t.Errorf("%s: %s is hardcoded in a rule, use the CSS variable", tc.page, tint)
			}
		}
	}
}

// TestThemeContrast keeps both palettes readable: every text colour the
// stylesheet puts on a surface must clear WCAG AA (4.5:1). The values come
// out of layout.html itself, so a hand-tuned colour cannot slip below the
// threshold, and the dark palette is written twice (the media query and the
// manual data-theme override) — the two copies must agree.
func TestThemeContrast(t *testing.T) {
	css := layoutTemplate(t)
	light := cssTokens(t, cssBlock(t, css, "\n  :root {"))
	media := cssTokens(t, cssBlock(t, css, "@media (prefers-color-scheme: dark)"))
	manual := cssTokens(t, cssBlock(t, css, `:root[data-theme="dark"]`))

	for name, value := range media {
		if got, ok := manual[name]; !ok || got != value {
			t.Errorf("dark palette drift: %s = %q in the media query, %q in the data-theme override", name, value, got)
		}
	}
	if len(media) != len(manual) {
		t.Errorf("dark palette drift: media query defines %d variables, data-theme override %d", len(media), len(manual))
	}

	pairs := [][2]string{
		{"bg", "text"},
		{"card", "text"},
		{"card", "muted"},
		{"card", "accent"},
		{"card", "ok-text"},
		{"card", "danger-text"},
		{"ok-bg", "ok-text"},
		{"danger-bg", "danger-text"},
		// 填滿的按鈕：底是強調色，字是 --on-accent。
		{"accent", "on-accent"},
	}
	for _, palette := range []struct {
		name   string
		tokens map[string]string
	}{
		{"light", light},
		{"dark", media},
	} {
		for _, pair := range pairs {
			ratio, ok := contrastRatio(palette.tokens[pair[0]], palette.tokens[pair[1]])
			if !ok {
				// 深色模式的淡底是半透明，疊在卡片上量不到；它們承載的字色
				// 在上面的 card/* 組合已經驗過。淺色模式則全部是實色。
				if palette.name == "light" {
					t.Errorf("light: cannot measure %s on %s (%q on %q)", pair[1], pair[0], palette.tokens[pair[1]], palette.tokens[pair[0]])
				}
				continue
			}
			if ratio < 4.5 {
				t.Errorf("%s: %s on %s = %.2f:1, want at least 4.5:1", palette.name, pair[1], pair[0], ratio)
			}
		}
	}
}

// TestThemeSwitchScript drives the switch the way a browser does: the head
// script applies a stored choice, the body script paints the button, and each
// click cycles 跟隨系統 → 淺色 → 深色 with the choice stored in between.
func TestThemeSwitchScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("未安裝 Node，略過主題切換腳本行為測試")
	}
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	rec := httptest.NewRecorder()
	r.Render(rec, http.StatusOK, "gatherings", GatheringsView{Nav: Nav{SignedIn: true, Label: "王小明"}})

	const script = `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const html = require("node:fs").readFileSync(0, "utf8");
const scripts = Array.from(html.matchAll(/<script>([\s\S]*?)<\/script>/g))
  .map(match => match[1]).filter(code => code.includes("gatherings-theme"));
assert.equal(scripts.length, 2, "頁面應有兩段主題腳本：載入前套用、載入後綁定");
function boot(stored) {
  const store = new Map(stored ? [["gatherings-theme", stored]] : []);
  const clicks = [];
  const button = {textContent: "◐", attrs: {},
    setAttribute(name, value) { this.attrs[name] = value; }};
  const root = {attrs: {},
    setAttribute(name, value) { this.attrs[name] = value; },
    removeAttribute(name) { delete this.attrs[name]; }};
  const document = {documentElement: root,
    querySelectorAll: selector => selector === "[data-theme-toggle]" ? [button] : [],
    addEventListener: (name, callback) => clicks.push(callback)};
  const localStorage = {
    getItem: key => store.has(key) ? store.get(key) : null,
    setItem: (key, value) => store.set(key, value),
    removeItem: key => store.delete(key)};
  const sandbox = vm.createContext({document, localStorage, window: {}});
  for (const code of scripts) vm.runInContext(code, sandbox);
  return {root, button, store,
    click() {
      for (const callback of clicks) {
        callback({target: {closest: () => button}, preventDefault() {}});
      }
    }};
}

// 沒有任何選擇：跟隨系統，不寫 data-theme。
const auto = boot("");
assert.equal(auto.root.attrs["data-theme"], undefined, "沒有選擇時不寫 data-theme");
assert.equal(auto.button.textContent, "◐");
assert.equal(auto.button.attrs["data-theme-state"], "auto");
auto.click();
assert.equal(auto.root.attrs["data-theme"], "light", "第一下切到淺色");
assert.equal(auto.store.get("gatherings-theme"), "light", "選擇要存起來");
assert.equal(auto.button.textContent, "☀");
auto.click();
assert.equal(auto.root.attrs["data-theme"], "dark");
assert.equal(auto.button.textContent, "☾");
assert.equal(auto.button.attrs["data-theme-state"], "dark");
auto.click();
assert.equal(auto.root.attrs["data-theme"], undefined, "第三下回到跟隨系統");
assert.equal(auto.store.has("gatherings-theme"), false, "跟隨系統時不留下選擇");
assert.equal(auto.button.textContent, "◐");

// 換頁後（新的一頁）沿用存下來的選擇：載入前就套用，按鈕也對上。
const resumed = boot("dark");
assert.equal(resumed.root.attrs["data-theme"], "dark", "載入前就套用深色，避免閃一下");
assert.equal(resumed.button.textContent, "☾");
resumed.click();
assert.equal(resumed.root.attrs["data-theme"], undefined, "深色之後回到跟隨系統");
assert.equal(resumed.store.has("gatherings-theme"), false);
`
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(rec.Body.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("主題切換腳本測試失敗: %v\n%s", err, out)
	}
}

// layoutTemplate returns the stylesheet template every page is rendered with.
func layoutTemplate(t *testing.T) string {
	t.Helper()
	b, err := templateFS.ReadFile("templates/layout.html")
	if err != nil {
		t.Fatalf("read layout.html: %v", err)
	}
	return string(b)
}

// cssBlock returns the text between the first "{" following marker and its
// matching "}".
func cssBlock(t *testing.T, css, marker string) string {
	t.Helper()
	i := strings.Index(css, marker)
	if i < 0 {
		t.Fatalf("%q not found in layout.html", marker)
	}
	open := strings.IndexByte(css[i:], '{')
	if open < 0 {
		t.Fatalf("%q has no declaration block", marker)
	}
	depth := 0
	for j := i + open; j < len(css); j++ {
		switch css[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return css[i+open+1 : j]
			}
		}
	}
	t.Fatalf("%q block is not closed", marker)
	return ""
}

var cssTokenRe = regexp.MustCompile(`(--[a-z0-9-]+):\s*([^;]+);`)

// cssTokens parses the --custom-property declarations in a CSS block.
func cssTokens(t *testing.T, block string) map[string]string {
	t.Helper()
	tokens := make(map[string]string, 24)
	for _, match := range cssTokenRe.FindAllStringSubmatch(block, -1) {
		tokens[strings.TrimPrefix(match[1], "--")] = strings.TrimSpace(match[2])
	}
	if len(tokens) == 0 {
		t.Fatalf("no CSS variables found in %.60q", block)
	}
	return tokens
}

// contrastRatio is the WCAG 2 contrast ratio of two colours; ok is false when
// either is not an opaque hex colour (the dark tints are semi-transparent).
func contrastRatio(a, b string) (float64, bool) {
	la, ok := hexLuminance(a)
	if !ok {
		return 0, false
	}
	lb, ok := hexLuminance(b)
	if !ok {
		return 0, false
	}
	hi, lo := math.Max(la, lb), math.Min(la, lb)
	return (hi + 0.05) / (lo + 0.05), true
}

// hexLuminance converts #rgb or #rrggbb to WCAG relative luminance.
func hexLuminance(colour string) (float64, bool) {
	hex := strings.TrimPrefix(strings.TrimSpace(colour), "#")
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	if len(hex) != 6 {
		return 0, false
	}
	var rgb [3]float64
	for i := range rgb {
		v, err := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
		if err != nil {
			return 0, false
		}
		c := float64(v) / 255
		if c <= 0.03928 {
			rgb[i] = c / 12.92
		} else {
			rgb[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*rgb[0] + 0.7152*rgb[1] + 0.0722*rgb[2], true
}
