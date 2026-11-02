package web

import (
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
				Gatherings: []model.Gathering{{Name: "年終尾牙"}},
			},
			want: []string{`<header class="nav">`, "王小明", `action="/logout"`, "登出", "年終尾牙", `href="/gatherings/new"`},
		},
		{
			page: "gatherings",
			data: GatheringsView{Nav: Nav{SignedIn: true, Label: "王小明"}},
			want: []string{`<header class="nav">`, "還沒有任何活動", `href="/gatherings/new"`},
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
			want: []string{`<header class="nav">`, "建立活動", `action="/gatherings"`, `value="年終尾牙"`, `type="datetime-local"`},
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
			page: "tables",
			data: TablesView{
				Nav:        Nav{SignedIn: true, Label: "王小明"},
				Gathering:  model.Gathering{ID: gid, Name: "年終尾牙"},
				Tables:     []model.Table{{ID: tid, Name: "主桌", Seats: 12, Position: 1}},
				TotalSeats: 12,
			},
			want: []string{`<header class="nav">`, "年終尾牙", "主桌", "12 座", "總座位數 12 座", `/gatherings/` + gid.String() + `/tables/new`, `/gatherings/` + gid.String() + `/tables/` + tid.String() + `/delete`, ">刪除</button>"},
		},
		{
			page: "tables",
			data: TablesView{Nav: Nav{SignedIn: true, Label: "王小明"}, Gathering: model.Gathering{ID: gid, Name: "年終尾牙"}},
			want: []string{`<header class="nav">`, "還沒有任何桌次", `/gatherings/` + gid.String() + `/tables/new`},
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
			want: []string{`<header class="nav">`, "新增桌次", `action="/gatherings/` + gid.String() + `/tables"`, `value="主桌"`, `value="12"`, `type="number"`},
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
			page: "error",
			data: ErrorView{},
			want: []string{`<header class="nav">`, "發生錯誤"},
			notWant: []string{"登出"},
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
