// Package web renders the server-side HTML pages from embedded templates.
package web

import (
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

//go:embed templates/*.html
var templateFS embed.FS

// pages are the site's templates; each defines "title" and "content"
// blocks and is executed together with layout.html.
var pages = []string{"login", "local_login", "landing", "gatherings", "gathering_form", "gathering_import", "dashboard", "images", "tables", "table_form", "table_batch", "guests", "guest_form", "guest_import", "groups", "group_form", "group_members", "seating", "gifts", "gift_form", "prizes", "prize_form", "prize_import", "testdata", "screen", "draw", "checkin", "qrcodes", "error"}

// Renderer holds the parsed page templates.
type Renderer struct {
	templates map[string]*template.Template
}

// funcs are the extra template functions available to every page.
var funcs = template.FuncMap{
	// uuidString renders a *uuid.UUID as its string form; a nil pointer
	// (an unseated guest) renders as "". Templates compare select option
	// values against it without touching the pointer.
	"uuidString": func(p *uuid.UUID) string {
		if p == nil {
			return ""
		}
		return p.String()
	},
	// hasGathering reports whether the sidebar's gathering context is
	// set. Templates must branch through it: a uuid.UUID is a [16]byte
	// array, which {{if}} always counts as true, nil UUID included.
	"hasGathering": func(id uuid.UUID) bool {
		return id != uuid.Nil
	},
	// commaInt renders i with thousands separators, e.g. 12000 → "12,000",
	// for ledger amounts.
	"commaInt": commaInt,
	// checkinTimeIn renders a guest's check-in time in the gathering's
	// own zone: just the clock time when it falls on today's date there
	// (the usual door case), the date and clock time otherwise; a nil
	// pointer (guest not checked in) renders as "", letting templates
	// branch with {{with}}.
	"checkinTimeIn": checkinTimeIn,
	// amountText renders a gift's cash amount, "" when the gift carried
	// no cash; the empty string lets templates branch with {{with}} or
	// {{if}} on it.
	"amountText": func(p *int64) string {
		if p == nil {
			return ""
		}
		return commaInt(*p)
	},
	// fileSize renders a stored file's byte count for the image
	// listings, e.g. "812 B", "240 KB", "3.4 MB".
	"fileSize": fileSize,
	// zoneTime renders a gathering's schedule time in its own timezone,
	// e.g. "2026-12-24 18:00"; a nil pointer (an unscheduled time)
	// renders as "", letting templates branch with {{with}}.
	"zoneTime": zoneTime,
}

// NewRenderer parses the embedded templates; it fails at startup if any
// template is malformed rather than erroring mid-request later.
func NewRenderer() (*Renderer, error) {
	r := &Renderer{templates: make(map[string]*template.Template, len(pages))}
	for _, page := range pages {
		t, err := template.New("layout.html").Funcs(funcs).
			ParseFS(templateFS, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s template: %w", page, err)
		}
		r.templates[page] = t
	}
	return r, nil
}

// Nav is the navigation state shown by layout.html on every page:
// a top bar when signed out, a sidebar when signed in.
type Nav struct {
	SignedIn bool   // true when the request carries a valid session
	Label    string // display name (or email) of the signed-in account

	// Hidden suppresses the whole navigation — neither the sidebar nor
	// the anonymous header — for print-oriented pages like the door QR
	// poster, which is meant to fill the window (and the sheet) on its
	// own.
	Hidden bool

	// GatheringID and GatheringName scope the sidebar's section links to
	// one gathering; both stay zero on pages outside a gathering, hiding
	// the group.
	GatheringID   uuid.UUID
	GatheringName string

	// Active names the sidebar link to highlight: one of "home",
	// "dashboard", "edit", "images", "tables", "guests", "groups",
	// "seating", "gifts", "prizes", "testdata"; "" highlights nothing.
	Active string
}

// LoginView is the data for the login page.
type LoginView struct {
	Nav // always the zero value: signed-in visitors are redirected away

	Error string // optional, a message key explaining a failed sign-in
}

// LocalLoginView is the data for the local password sign-in page, the
// offline fallback when the OIDC provider cannot be reached.
type LocalLoginView struct {
	Nav // always the zero value: signed-in visitors are redirected away

	Email string // the submitted account name, re-filled after a failure
	Error string // optional user-facing message explaining a failed sign-in
}

// LandingView is the data for the public landing page (/landing), the page
// anonymous visitors are sent to. Nav is always Nav{Hidden: true}: the page
// brings its own header and call to action, so neither the sidebar nor the
// anonymous header frames it.
type LandingView struct {
	Nav
}

// CheckinView is the data for the guest self check-in page — the anonymous
// page a check-in key's link (/checkin/{key}) opens. Exactly one of its
// three states renders: the unknown-key card, the credential form, or the
// success card.
type CheckinView struct {
	// Nav is always Nav{Hidden: true}: the page is a dead end for guests,
	// so neither the sidebar nor the anonymous header frames it.
	Nav

	// NotFound renders the unknown-link card instead; an unrecognized key
	// reveals neither a gathering nor its guests.
	NotFound bool

	// Key is the check-in key from the URL; the form posts back to it.
	Key string

	// Gathering is the gathering the key resolves to, shown so the guest
	// can confirm they are at the right event before typing credentials.
	Gathering model.Gathering

	// Guest is the guest the submitted credentials named; set only on the
	// success card, so the page never leaks a guest name before the
	// account and password prove who walked up.
	Guest *model.Guest

	// AlreadyCheckedIn is true when Guest was checked in before this
	// submission; the card then shows the original time instead of
	// claiming a fresh check-in.
	AlreadyCheckedIn bool

	// TableName is the table the guest is seated at, empty while the
	// host has not seated them yet. The success card names it so the
	// guest walks straight to their seat instead of hunting for the
	// seating chart at the door.
	TableName string

	// Error is an optional validation message shown above the fields.
	Error string

	// Account echoes the submitted account so a failed attempt does not
	// force retyping; the password is never echoed.
	Account string
}

// QRCodesView is the data for one gathering's door check-in QR page: the
// single QR every guest scans. The page is print-oriented, so its Nav is
// always Nav{Hidden: true} — no sidebar or header frames the poster.
type QRCodesView struct {
	Nav

	Gathering model.Gathering

	// URL is the absolute /checkin/{key} address the QR encodes, shown as
	// text below the image as a fallback for unscannable prints.
	URL string

	// QR is the QR PNG as a data URI, so the page renders and prints from
	// a single request. It carries template.URL because html/template
	// otherwise filters data: URIs out of src attributes; the bytes come
	// from the QR encoder in this process, never from user input.
	QR template.URL

	// BaseURL is the origin the QR link was built from, shown so the
	// host notices before printing if they opened the page as localhost.
	BaseURL string
}

// GatheringsView is the data for the signed-in home page: the account's
// own gatherings.
type GatheringsView struct {
	Nav

	Gatherings []model.Gathering
}

// GatheringForm carries the raw form values as strings so invalid input
// can be echoed back into the form untouched. StartsAt and EndsAt use
// the datetime-local value format (see datetimeLocal).
type GatheringForm struct {
	Name        string
	Description string
	StartsAt    string
	EndsAt      string

	// TimeZone is the IANA zone name the schedule is read and shown in,
	// e.g. "Asia/Taipei"; blank keeps the server's local zone.
	TimeZone string

	// TextColor is the 大屏文字顏色 as a #rrggbb hex value, empty when
	// the screen keeps its default palette.
	TextColor string

	// FireworksScale is the 中獎煙花大小 as the raw number the host typed,
	// a multiplier of the default spread. It stays a string so an invalid
	// submission can be echoed back untouched; blank keeps the default.
	FireworksScale string

	// FireworksSparks is the 中獎煙花火花數 as the raw number the host
	// typed, the sparks each burst sprays; blank keeps the default.
	FireworksSparks string

	// FireworksSparkScale is the 火花大小 as the raw number the host typed,
	// a multiplier of the stock spark; blank keeps the default.
	FireworksSparkScale string

	// ScreenQRCode is the 大屏簽到 QR 碼 switch: when ticked the projected
	// screen shows the gathering's check-in QR in its corner.
	ScreenQRCode bool

	// CheckinAccountLabel and CheckinPasswordLabel are the 簽到頁欄位標籤,
	// empty when the check-in page keeps its default 簽到帳號 / 簽到密碼.
	CheckinAccountLabel  string
	CheckinPasswordLabel string
}

// GatheringFormView drives the shared create/edit form template.
type GatheringFormView struct {
	Nav

	Form GatheringForm

	// Action is where the form posts to: /gatherings or /gatherings/{id}.
	Action string
	// Title and SubmitLabel differentiate create from edit.
	Title       string
	SubmitLabel string

	// DeleteAction is set only when editing; the template renders a
	// delete button posting there.
	DeleteAction string

	// ExportAction is set only when editing; the template renders a
	// link downloading the gathering as JSON.
	ExportAction string

	// Error is an optional validation message shown above the fields.
	Error string

	// Stay marks the edit form, which saves over the API and swaps its
	// refreshed body in place instead of navigating away. The create form
	// leaves it false: once the gathering exists the host belongs on the
	// list, not on a page that would create a second one.
	Stay bool

	// Saved marks the body re-rendered straight after a save, which shows
	// the 已儲存 notice above the fields.
	Saved bool
}

// GatheringImportView drives the activity import form: the upload of a
// JSON file exported from another gathering, which creates a new one.
type GatheringImportView struct {
	Nav

	// Action is where the form posts: /gatherings/import.
	Action string

	// Error is an optional whole-file message shown above the fields.
	Error string
	// Problems are per-item validation messages, e.g. "第 3 位賓客：…".
	Problems []string
}
type TablesView struct {
	Nav

	Gathering model.Gathering
	Tables    []model.Table

	// TotalSeats sums the tables' Seats for the header summary.
	TotalSeats int
}

// TableForm carries the raw form values as strings so invalid input can
// be echoed back into the form untouched. Seats and Position are numeric
// but arrive as free-form text and are parsed server-side.
type TableForm struct {
	Name     string
	Seats    string
	Position string
}

// TableFormView drives the shared create/edit table form template.
type TableFormView struct {
	Nav

	// GatheringID scopes the form; the cancel link returns to the
	// gathering's table list.
	GatheringID uuid.UUID
	Form        TableForm

	// Action is where the form posts to: /gatherings/{gid}/tables or
	// /gatherings/{gid}/tables/{tid}.
	Action string
	// Title and SubmitLabel differentiate create from edit.
	Title       string
	SubmitLabel string

	// DeleteAction is set only when editing; the template renders a
	// delete button posting there.
	DeleteAction string

	// Error is an optional validation message shown above the fields.
	Error string
}

// TableBatchForm carries the raw batch-create form values as strings so
// invalid input can be echoed back untouched. Count, Seats and Start are
// numeric but arrive as free-form text and are parsed server-side.
type TableBatchForm struct {
	Template string
	Count    string
	Seats    string
	Start    string
}

// TableBatchFormView drives the batch table create form template.
type TableBatchFormView struct {
	Nav

	// GatheringID scopes the form; the cancel link returns to the
	// gathering's table list.
	GatheringID uuid.UUID
	Form        TableBatchForm

	// Action is where the form posts: /gatherings/{gid}/tables/batch.
	Action string

	// Error is an optional validation message shown above the fields.
	Error string
}

// GuestGroupsView 提供群組列表與各群組的成員人數。
type GuestGroupsView struct {
	Nav
	Gathering model.Gathering
	Groups    []GuestGroupSummary
}

// GuestGroupSummary is one row of the group list. CanMoveUp and
// CanMoveDown say whether the row's 上移/下移 buttons apply: the first and
// last group of the host's order sit at an end and have nothing to swap
// with.
type GuestGroupSummary struct {
	Group       model.GuestGroup
	MemberCount int64
	CanMoveUp   bool
	CanMoveDown bool
}

// GuestGroupFormView 用於新增及編輯群組名稱。
type GuestGroupFormView struct {
	Nav
	GatheringID   uuid.UUID
	Name          string
	Action        string
	Title         string
	SubmitLabel   string
	DeleteAction  string
	MembersAction string
	Error         string
}

// GuestGroupMembersView 只列出同場活動的賓客，並標示目前群組的成員。
type GuestGroupMembersView struct {
	Nav
	Gathering   model.Gathering
	Group       model.GuestGroup
	Guests      []GuestGroupChoice
	MemberCount int
	Action      string
	Error       string
	Saved       bool
}

type GuestGroupChoice struct {
	Guest    model.Guest
	Selected bool
}

// GuestsView is the data for one gathering's guest management page.
type GuestsView struct {
	Nav

	Gathering model.Gathering
	Guests    []model.Guest

	// TotalCount and CheckedInCount summarise the whole gathering's list
	// for the header "共 N 位賓客 · 已簽到 X", independent of any filter.
	TotalCount     int
	CheckedInCount int

	// Query and Status hold the list's search filter as submitted, so the
	// form keeps what the host typed across in-place refreshes.
	Query  string
	Status string

	// Filtered is true when a search is narrowing Guests.
	Filtered bool
}

// GuestForm carries the raw form values as strings so invalid input can
// be echoed back into the form untouched.
type GuestForm struct {
	Name        string
	Account     string
	Password    string
	PersonCount string
}

// GuestFormView drives the shared create/edit guest form template.
type GuestFormView struct {
	Nav

	// GatheringID scopes the form; the cancel link returns to the
	// gathering's guest list.
	GatheringID uuid.UUID
	Form        GuestForm

	// Action is where the form posts to: /gatherings/{gid}/guests or
	// /gatherings/{gid}/guests/{guestID}.
	Action string
	// Title and SubmitLabel differentiate create from edit.
	Title       string
	SubmitLabel string

	// DeleteAction is set only when editing; the template renders a
	// delete button posting there.
	DeleteAction string

	// Error is an optional validation message shown above the fields.
	Error string
}

// GuestImportView drives the guest list import form template.
type GuestImportView struct {
	Nav

	// GatheringID scopes the form; the cancel link returns to the
	// gathering's guest list.
	GatheringID uuid.UUID

	// Action is where the form posts: /gatherings/{gid}/guests/import.
	Action string
	// TemplateAction downloads the .xlsx template the upload must follow.
	TemplateAction string

	// Error is an optional whole-file message shown above the fields.
	Error string
	// RowErrors are per-row validation messages, e.g. "第 5 列：…".
	RowErrors []string
}

// GiftsView is the data for one gathering's gift ledger page.
type GiftsView struct {
	Nav

	Gathering model.Gathering
	Gifts     []model.Gift

	// TotalAmount sums the entries' cash amounts for the header summary;
	// a gift that carried no cash contributes nothing.
	TotalAmount int64
}

// GiftForm carries the raw form values as strings so invalid input can
// be echoed back into the form untouched. Amount is numeric but arrives
// as free-form text and is parsed server-side; GuestID is the giver
// select's option value ("" when unlinked).
type GiftForm struct {
	Name        string
	GuestID     string
	Amount      string
	Description string
}

// GiftFormView drives the shared create/edit gift form template.
type GiftFormView struct {
	Nav

	// GatheringID scopes the form; the cancel link returns to the
	// gathering's gift ledger.
	GatheringID uuid.UUID
	Form        GiftForm

	// Guests fills the optional giver select with the gathering's guest
	// list, in entry order.
	Guests []model.Guest

	// Action is where the form posts to: /gatherings/{gid}/gifts or
	// /gatherings/{gid}/gifts/{giftID}.
	Action string
	// Title and SubmitLabel differentiate create from edit.
	Title       string
	SubmitLabel string

	// DeleteAction is set only when editing; the template renders a
	// delete button posting there.
	DeleteAction string

	// Error is an optional validation message shown above the fields.
	Error string
}

// PrizesView is the data for one gathering's prize management page.
type PrizesView struct {
	Nav

	Gathering model.Gathering
	Prizes    []model.Prize

	// Winners groups the gathering's winner records by prize tier, in draw
	// order within each tier. The list counts each tier's quota down by its
	// records and shows the names it has drawn so far.
	Winners map[uuid.UUID][]model.Winner

	// PrizeGroups names the guest group each tier is limited to (限定群組),
	// keyed by prize ID. A tier missing from it is open to everyone.
	PrizeGroups map[uuid.UUID]string

	// TotalQuantity sums the tiers' quantities for the header summary.
	TotalQuantity int

	// Error is a banner message shown at the top of the list; set when a
	// draw was refused (the tier not on stage, its quota exhausted, or an
	// empty pool), carried back by the ?draw= redirect parameter, or when
	// an API call was refused (e.g. a blank prize name).
	Error string
}

// TestDataView is the data for one gathering's 測試數據 page: the single
// place holding the tools that generate demo data for a gathering (隨機
// 賓客、隨機獎項). The page only needs the gathering those generators
// scope to; the generators themselves run in the browser and post to the
// existing create endpoints.
type TestDataView struct {
	Nav

	Gathering model.Gathering
}

// ScreenView is the data for one gathering's projected screen (大屏). It
// carries only the tiers being drawn — 正在抽獎 — paired with the winner
// names already drawn for them, and only while the gathering itself is
// 抽獎中; in its other phases the screen carries no draw content at all.
// The screen is projected, not operated, so it carries no navigation, no
// controls and no gathering name: nothing is on it but the draw itself.
type ScreenView struct {
	Nav

	Prizes []StagedPrize

	// BackgroundURL is the host's uploaded 大屏背景, blank when the
	// gathering has none and the screen keeps its plain background.
	BackgroundURL string

	// TextColor is the host's chosen colour for the screen's large type,
	// blank when the gathering keeps the default palette.
	TextColor string

	// FireworksScale is the spread multiplier for the 中獎煙花 the screen
	// paints when a winner is revealed; 1 is the stock size.
	FireworksScale float64

	// FireworksSparks is how many sparks each burst sprays on the screen;
	// 48 is the stock backdrop.
	FireworksSparks int

	// FireworksSparkScale is the size multiplier each spark is drawn with
	// on the screen; 1 is the stock spark.
	FireworksSparkScale float64

	// EventsURL is the Server-Sent Events stream that pushes the screen's
	// live part when the host switches prize statuses or draws a winner.
	EventsURL string

	// QRCode is the 大屏簽到 QR 碼 as an image data URI, blank when the
	// host has switched it off; CheckinURL is the door link it encodes.
	QRCode     template.URL
	CheckinURL string
}

// WinnerLabel is one drawn winner as the draw pages show them: the guest's
// name with the account (帳號) beside it, printed in smaller type under the
// name so two guests who share a name can be told apart. Account is blank on
// records drawn before winner accounts were written down.
type WinnerLabel struct {
	Name    string
	Account string
}

// StagedPrize is one tier being drawn on the draw screen paired with the
// winners already drawn for it, in draw order. The card shows those names
// while the roll keeps flickering for the slots that remain open.
type StagedPrize struct {
	Prize   model.Prize
	Winners []WinnerLabel

	// Pool holds the names of the guests a draw of this tier may still
	// pick: checked in, not a winner yet and, when the tier has a 限定群組,
	// a member of that group. The tier's card rolls through them, the
	// stage's "who will it be" flicker.
	Pool []string

	// GroupName is the tier's 限定群組, blank when anyone may win it.
	GroupName string

	// RandomNames holds the names of the gathering's other tiers still to
	// be drawn: the prize names the screen rolls through when a tier put
	// on stage by 隨機下一份 makes its entrance. It is filled only for the
	// screen and only for a tier carrying a Prize.RandomToken.
	RandomNames []string
}

// DrawControlView is the data for one gathering's draw control page
// (抽獎控制): the hand-held page — usually a phone — the host draws from
// while the big screen shows the roll. It carries no sidebar (Nav is
// always Nav{Hidden: true}), only a back link to the dashboard, the tiers
// being drawn (正在抽獎) with their winners so far, and a 抽出一位 button —
// plus, for a 群組 tier, the gathering's guest groups as buttons.
type DrawControlView struct {
	Nav

	Gathering model.Gathering

	// Prizes are the tiers being drawn, in draw order; empty while the
	// host has not put any tier on stage.
	Prizes []StagedPrize

	// Groups are the gathering's guest groups in the host's order (see
	// GuestGroup.Position), shown as buttons on a 群組 tier: a tap sets
	// the tier's group. Left empty while no 群組 tier is on stage.
	Groups []model.GuestGroup

	// PoolSize is how many guests a draw may still pick: checked in and
	// not a winner yet. A tier with a 限定群組 counts its own, smaller pool
	// in its StagedPrize.Pool.
	PoolSize int

	// Back is the draw form's "back" value that brings the host back to
	// this page after the draw instead of to the prize list.
	Back string

	// Error is a banner message shown above the tiers; set when a draw
	// was refused, carried back by the ?draw= redirect parameter.
	Error string

	// Version fingerprints the body's state. The page carries the version
	// of the body it was served, and every refreshed body travels with
	// its own, so a live page can skip a push it already shows — the body
	// its own action just brought in — instead of swapping it again.
	Version string
}

// ScreenStatusView is the live part of the screen (大屏): the tiers being
// drawn (正在抽獎) with the winners already drawn for each, and the names of
// the guests each card may still roll through. The screen page renders it
// inline for the initial state and the SSE stream re-renders it as the
// "screen-status" fragment after every change. Unless the gathering is 抽獎中
// and a tier is 正在抽獎 the fragment carries nothing but the backdrop.
type ScreenStatusView struct {
	Prizes []StagedPrize

	// BackgroundURL is the 大屏背景 the screen shows, as on ScreenView. The
	// fragment carries it so a background uploaded while the screen is
	// projected swaps in with the next push instead of waiting for a
	// reload.
	BackgroundURL string

	// QRCode is the 大屏簽到 QR 碼 as an image data URI, blank when the
	// host has switched it off; CheckinURL is the door link it encodes.
	// They travel in the fragment so switching the QR on or off reaches
	// the projected screen with the next push, without a reload.
	QRCode     template.URL
	CheckinURL string
}

// PrizeForm carries the raw form values as strings so invalid input can
// be echoed back into the form untouched. Quantity and Position are
// numeric but arrive as free-form text and are parsed server-side.
// DrawMethod is the selected method's value, blank meaning 普通. GroupID
// is the selected 限定群組's ID, blank meaning everyone may win.
type PrizeForm struct {
	Name       string
	Quantity   string
	Position   string
	DrawMethod string
	GroupID    string
}

// PrizeFormView drives the shared create/edit prize form template.
type PrizeFormView struct {
	Nav

	// GatheringID scopes the form; the cancel link returns to the
	// gathering's prize list.
	GatheringID uuid.UUID
	Form        PrizeForm

	// DrawMethods fill the draw method select, in form order.
	DrawMethods []model.PrizeDrawMethod

	// Groups fill the 限定群組 select after its blank 所有人 option: the
	// gathering's guest groups in the host's order.
	Groups []model.GuestGroup

	// Action is where the form posts to: /gatherings/{gid}/prizes or
	// /gatherings/{gid}/prizes/{prizeID}.
	Action string
	// Title and SubmitLabel differentiate create from edit.
	Title       string
	SubmitLabel string

	// DeleteAction is set only when editing; the template renders a
	// delete button posting there.
	DeleteAction string

	// Error is an optional validation message shown above the fields.
	Error string
}

// PrizeImportView is the data for the prize import page.
type PrizeImportView struct {
	Nav

	// GatheringID scopes the form; the cancel link returns to the
	// gathering's prize list.
	GatheringID uuid.UUID

	// Action is where the form posts: /gatherings/{gid}/prizes/import.
	Action string
	// TemplateAction downloads the .xlsx template the upload must follow.
	TemplateAction string

	// Error is an optional whole-file message shown above the fields.
	Error string
	// RowErrors are per-row validation messages, e.g. "第 5 列：…".
	RowErrors []string
}

// GatheringImagesView is the data for one gathering's image page: the
// upload form and the images already stored, grouped by purpose.
type GatheringImagesView struct {
	Nav

	Gathering model.Gathering

	// Groups holds one group per purpose, in the order the upload form
	// offers them — a purpose with no image included, so the page always
	// says what can be uploaded instead of hiding the section.
	Groups []GatheringImageGroup

	// Count is the total number of images across the groups, for the
	// header summary.
	Count int

	// Action is where the upload form posts: /gatherings/{id}/images.
	Action string

	// Types fill the purpose select, in form order.
	Types []model.GatheringImageType

	// SelectedType echoes the chosen purpose after a failed upload so
	// the select keeps the host's choice; blank selects the first type.
	SelectedType model.GatheringImageType

	// Error is an optional validation message shown above the form.
	Error string
}

// GatheringImageGroup is the images of one purpose, in display order.
type GatheringImageGroup struct {
	Type   model.GatheringImageType
	Images []GatheringImageItem
}

// GatheringImageItem is one stored image paired with its file's
// metadata — never its bytes, which the page fetches through the image's
// own URL per thumbnail.
type GatheringImageItem struct {
	Image model.GatheringImage
	File  model.File

	// URL serves the bytes; the page uses it as the thumbnail's src.
	URL string

	// DeleteAction is where the tile's delete button posts.
	DeleteAction string
}

// SeatedTable is one table on the seating page together with the guests
// seated at it.
type SeatedTable struct {
	Table       model.Table
	Guests      []model.Guest
	PersonCount int // 此桌所有賓客的座位人數合計。

	// Overfull 表示入座人數超過桌次容量；僅提示，不阻擋安排。
	Overfull bool
}

// SeatingView is the data for one gathering's seating page.
type SeatingView struct {
	Nav

	Gathering model.Gathering

	// Tables holds every table of the gathering in seating order, seated
	// guests grouped under each.
	Tables []SeatedTable

	// Unseated are the gathering's guests without a table, in entry
	// order, pooled below the tables.
	Unseated []model.Guest

	// 座位統計僅加總人數，不代表賓客筆數或簽到數。
	SeatedCount   int
	UnseatedCount int
	GuestTotal    int
}

// DashboardView is the data for one gathering's live dashboard: the
// numbers the host watches at the venue.
type DashboardView struct {
	Nav

	Gathering model.Gathering

	// Guest totals and the check-in progress they imply.
	GuestTotal     int64
	CheckedIn      int64
	NotCheckedIn   int64
	CheckinPercent int64

	// 座位安排按人數加總；簽到統計仍按賓客筆數計算。
	PersonTotal    int64
	Seated         int64
	Unseated       int64
	TableCount     int64
	TotalSeats     int64
	OverfullTables int64

	// Gift ledger totals: all entries, how many carried cash, and the
	// cash sum.
	GiftCount     int64
	CashGiftCount int64
	GiftTotal     int64

	// Prize tiers, the quota they add up to, and how many winners have
	// been drawn against it.
	PrizeCount    int64
	PrizeQuantity int64
	WinnerCount   int64

	// RecentCheckins are the most recently checked-in guests, newest
	// first, for the dashboard's arrival feed.
	RecentCheckins []model.Guest

	// UpdatedAt is when the page was rendered, shown as data freshness.
	UpdatedAt time.Time
}

// DatetimeLocalLayout is the value format of <input type="datetime-local">
// (YYYY-MM-DDTHH:MM), used both for parsing submissions and prefilling.
const DatetimeLocalLayout = "2006-01-02T15:04"

// fileSize renders a stored file's byte count for image listings:
// "812 B", "240 KB", "3.4 MB". Stored sizes are always positive (see
// model.File), so the zero case never renders in practice.
func fileSize(size int64) string {
	switch {
	case size < 1024:
		return strconv.FormatInt(size, 10) + " B"
	case size < 1<<20:
		return strconv.FormatFloat(float64(size)/1024, 'f', 0, 64) + " KB"
	default:
		return strconv.FormatFloat(float64(size)/(1<<20), 'f', 1, 64) + " MB"
	}
}

// commaInt renders i grouped in threes: 12000 → "12,000", -12000 →
// "-12,000", 600 → "600". Negative amounts never render today (the form
// rejects them), but grouping them correctly costs nothing.
func commaInt(i int64) string {
	s := strconv.FormatInt(i, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// checkinTimeIn renders t in the gathering's zone for the guest list,
// the check-in card and the dashboard's arrival feed, relative to the
// moment of rendering; checkinTimeInAt is the same against a fixed now,
// for tests.
func checkinTimeIn(t *time.Time, zone string) string {
	return checkinTimeInAt(t, zone, time.Now())
}

// checkinTimeInAt drops the date while t falls on the same date as now
// in the zone — the door case, where guest and host read the same wall
// clock — and prefixes it otherwise, so an earlier day's check-in is not
// mistaken for today's. An empty or unknown zone keeps the server's
// local zone, like every other zoned render.
func checkinTimeInAt(t *time.Time, zone string, now time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	loc := model.LocationOf(zone)
	local, today := t.In(loc), now.In(loc)
	if y, m, d := local.Date(); y == today.Year() && m == today.Month() && d == today.Day() {
		return local.Format("15:04")
	}
	return local.Format("2006-01-02 15:04")
}

// FormatDatetimeLocal renders t for a datetime-local input; a nil or
// zero time renders as empty.
func FormatDatetimeLocal(t *time.Time) string {
	return FormatDatetimeLocalIn(t, "")
}

// FormatDatetimeLocalIn renders t for a datetime-local input in the given
// IANA zone; a nil or zero time renders as empty, and an empty or unknown
// zone keeps the server's local zone.
func FormatDatetimeLocalIn(t *time.Time, zone string) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.In(model.LocationOf(zone)).Format(DatetimeLocalLayout)
}

// zoneTime renders an optional schedule time in the gathering's timezone
// for the list and check-in pages, e.g. "2026-12-24 18:00".
func zoneTime(t *time.Time, zone string) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.In(model.LocationOf(zone)).Format("2006-01-02 15:04")
}

// ErrorView is the data for the generic error page.
type ErrorView struct {
	Nav
}

// Render writes the page as HTML with the given HTTP status.
func (r *Renderer) Render(w http.ResponseWriter, status int, page string, data any) {
	t, ok := r.templates[page]
	if !ok {
		http.Error(w, "unknown page "+page, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := t.ExecuteTemplate(w, "layout.html", data); err != nil {
		// The response has started; nothing to do but log-less fail.
		_ = err
	}
}

// Fragment renders one named block of a page template into a string, for
// responses that update part of a page instead of replacing it — the draw
// screen's SSE stream sends such a fragment with every change.
func (r *Renderer) Fragment(page, name string, data any) (string, error) {
	t, ok := r.templates[page]
	if !ok {
		return "", fmt.Errorf("unknown page %s", page)
	}
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, name, data); err != nil {
		return "", err
	}
	return b.String(), nil
}
