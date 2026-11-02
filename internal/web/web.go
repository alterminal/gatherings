// Package web renders the server-side HTML pages from embedded templates.
package web

import (
	"embed"
	"fmt"
	"html/template"
	"net/http"

	"gatherings/internal/model"
)

//go:embed templates/*.html
var templateFS embed.FS

// pages are the site's templates; each defines "title" and "content"
// blocks and is executed together with layout.html.
var pages = []string{"login", "index", "error"}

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

// LoginView is the data for the login page.
type LoginView struct {
	Error string // optional, a message key explaining a failed sign-in
}

// IndexView is the data for the signed-in home page.
type IndexView struct {
	Account *model.Account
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
