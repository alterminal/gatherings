// Package web renders the server-side HTML pages from embedded templates.
package web

import (
	"embed"
	"fmt"
	"html/template"
	"net/http"
	"time"

	"github.com/google/uuid"

	"gatherings/internal/model"
)

//go:embed templates/*.html
var templateFS embed.FS

// pages are the site's templates; each defines "title" and "content"
// blocks and is executed together with layout.html.
var pages = []string{"login", "gatherings", "gathering_form", "tables", "table_form", "guests", "guest_form", "error"}

// Renderer holds the parsed page templates.
type Renderer struct {
	templates map[string]*template.Template
}

// NewRenderer parses the embedded templates; it fails at startup if any
// template is malformed rather than erroring mid-request later.
func NewRenderer() (*Renderer, error) {
	r := &Renderer{templates: make(map[string]*template.Template, len(pages))}
	for _, page := range pages {
		t, err := template.ParseFS(templateFS, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s template: %w", page, err)
		}
		r.templates[page] = t
	}
	return r, nil
}

// Nav is the navigation bar state shown by layout.html on every page.
type Nav struct {
	SignedIn bool   // true when the request carries a valid session
	Label    string // display name (or email) of the signed-in account
}

// LoginView is the data for the login page.
type LoginView struct {
	Nav // always the zero value: signed-in visitors are redirected away

	Error string // optional, a message key explaining a failed sign-in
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

	// Error is an optional validation message shown above the fields.
	Error string
}

// TablesView is the data for one gathering's table management page.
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

// GuestsView is the data for one gathering's guest management page.
type GuestsView struct {
	Nav

	Gathering model.Gathering
	Guests    []model.Guest
}

// GuestForm carries the raw form values as strings so invalid input can
// be echoed back into the form untouched.
type GuestForm struct {
	Name     string
	Password string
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

// DatetimeLocalLayout is the value format of <input type="datetime-local">
// (YYYY-MM-DDTHH:MM), used both for parsing submissions and prefilling.
const DatetimeLocalLayout = "2006-01-02T15:04"

// FormatDatetimeLocal renders t for a datetime-local input; a nil or
// zero time renders as empty.
func FormatDatetimeLocal(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.Local().Format(DatetimeLocalLayout)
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
