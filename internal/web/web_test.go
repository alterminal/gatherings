package web

import (
	"html/template"
	"net/http"
	"net/http/httptest"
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
			want: []string{`<aside class="sidebar">`, "還沒有任何活動", `href="/gatherings/new"`},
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
			want: []string{`<aside class="sidebar">`, "建立活動", `action="/gatherings"`, `value="年終尾牙"`, `type="datetime-local"`},
			// Delete is only rendered when editing.
			notWant: []string{"刪除活動"},
		},
		{
			page: "gathering_form",
			data: GatheringFormView{
				Nav:          Nav{SignedIn: true, Label: "王小明"},
				Action:       "/gatherings/08ecb7d8-92b1-4c69-a5c5-93a0959e6f82",
				Title:        "編輯活動",
				SubmitLabel:  "儲存變更",
				DeleteAction: "/gatherings/08ecb7d8-92b1-4c69-a5c5-93a0959e6f82/delete",
				Error:        "結束時間必須晚於開始時間。",
			},
			want: []string{"編輯活動", "儲存變更", "刪除活動", "/delete", "結束時間必須晚於開始時間。"},
		},
		{
			// The random guest generator is a front-end convenience on the
			// guest list: it posts to the regular create endpoint, so it
			// renders even when the list is still empty.
			page: "guests",
			data: GuestsView{
				Nav:       Nav{SignedIn: true, Label: "王小明"},
				Gathering: model.Gathering{ID: gid, Name: "年終尾牙"},
			},
			want: []string{"還沒有任何賓客", "隨機生成", `data-random-guests`, `data-action="/gatherings/` + gid.String() + `/guests"`, "document.querySelector('[data-random-guests]')"},
		},
		{
			page: "guests",
			data: GuestsView{
				Nav:            Nav{SignedIn: true, Label: "王小明"},
				Gathering:      model.Gathering{ID: gid, Name: "年終尾牙"},
				Guests:         []model.Guest{{ID: tid, Name: "王小明", Account: "ABC234", Password: "XYZ789"}},
				CheckedInCount: 0,
			},
			want: []string{"賓客管理", "王小明", "ABC234", "隨機生成", "位賓客"},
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
			want: []string{`<header class="nav">`, "文華婚宴", "已開始", `action="/checkin/8XQ2M7KT"`, "簽到帳號", "簽到密碼", `type="password"`},
			// The form names the event but never the guest behind the key,
			// and guests never sign in.
			notWant: []string{"登出", "簽到成功"},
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
				TotalQuantity: 11,
			},
			want: []string{`<aside class="sidebar">`, "年終尾牙", "共 2 個獎項", "總名額 11 名", "頭獎：iPhone 17", "10 名 · 順序 1", `/gatherings/` + gid.String() + `/prizes/new`, `/gatherings/` + gid.String() + `/prizes/` + tid.String() + `/delete`, ">刪除</button>", "隨機生成", `data-random-prizes`, `data-action="/gatherings/` + gid.String() + `/prizes"`},
		},
		{
			page: "prizes",
			data: PrizesView{Nav: Nav{SignedIn: true, Label: "王小明"}, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}},
			want: []string{`<aside class="sidebar">`, "還沒有任何獎品", `/gatherings/` + gid.String() + `/prizes/new`, "隨機生成", "個獎項"},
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

// 跑馬燈保留候選名單與名額條件，初始頁面和 SSE 片段使用同一份模板。
func TestRenderScreenMarquee(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	cases := []struct {
		name     string
		guests   []string
		winners  []string
		wantRoll bool
	}{
		{name: "單一嘉賓", guests: []string{"王小明"}, wantRoll: true},
		{name: "多位嘉賓", guests: []string{"王小明", "李小美", "陳大同"}, wantRoll: true},
		{name: "姓名安全轉義", guests: []string{`<img src=x onerror=alert(1)>`}, wantRoll: true},
		{name: "候選名單為空"},
		{name: "名額已滿", guests: []string{"李小美"}, winners: []string{"王小明"}},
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
				"status.innerHTML = html;\n      startRolls();",
				`window.addEventListener("resize", function () {`,
				// 新中獎者先演出加速動畫，再原地揭曉名字。
				`data-prize-id="`,
				`window.requestAnimationFrame(frame)`,
				`winner.className = "draw-roll-winner"`,
				`winner.textContent = names.join("、")`,
				`pending = update.html`,
				`@keyframes draw-roll-win`,
				// 切換獎項時下台的卡片先退場，新上台的卡片再進場。
				`classList.add("draw-leave")`,
				`classList.add("draw-enter")`,
				`@keyframes draw-leave`,
				`@keyframes draw-enter`,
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
	for _, page := range []string{"images", "tables", "guests", "groups", "seating", "gifts", "prizes"} {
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
		}
		rec := httptest.NewRecorder()
		r.Render(rec, http.StatusOK, page, data)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want %d", page, rec.Code, http.StatusOK)
		}
		body := rec.Body.String()
		for _, sec := range []string{"edit", "images", "tables", "guests", "groups", "seating", "gifts", "prizes"} {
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

func TestCheckinTime(t *testing.T) {
	now, err := time.ParseInLocation("2006-01-02 15:04", "2026-11-03 19:05", time.Local)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	at := func(s string) *time.Time {
		t.Helper()
		ts, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatalf("parse %q: %v", s, err)
		}
		return &ts
	}
	cases := []struct {
		name string
		ts   *time.Time
		want string
	}{
		{"nil keeps the guest unchecked", nil, ""},
		{"same day renders clock time only", at("2026-11-03 09:00"), "09:00"},
		{"earlier date renders date and clock time", at("2026-11-02 23:58"), "2026-11-02 23:58"},
		{"later date renders date and clock time", at("2026-11-04 00:12"), "2026-11-04 00:12"},
	}
	for _, tc := range cases {
		if got := checkinTimeAt(tc.ts, now); got != tc.want {
			t.Errorf("%s: checkinTimeAt = %q, want %q", tc.name, got, tc.want)
		}
	}
}
