package gatherings

// 賓客管理（掛在單一活動下的 /gatherings/{id}/guests...）：表單解析、
// 簽到帳密產生與搜尋篩選等共用邏輯。頁面已遷移到 React 前端，JSON API
// 位於 api_guests.go、匯入位於 guests_import.go；此檔保留舊的範本下載
// 路由與共用的驗證程式。

import (
	"crypto/rand"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"gatherings/internal/database"
	"gatherings/internal/model"
)

const (
	// guestCodeLength is how many characters a generated account or
	// check-in code counts. Six leaves 31^6 ≈ 887 million combinations —
	// far beyond any real guest list — while staying easy to read and type.
	guestCodeLength = 6

	// guestCodeCharset is the alphabet generated accounts and codes draw
	// from: digits and uppercase letters minus the look-alike pairs 0/O,
	// 1/I and 1/L, so a code survives being read aloud or typed on a phone.
	guestCodeCharset = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

	// guestCreateAttempts bounds how often createGuest redraws a blank
	// account or password after colliding with a guest already on the
	// gathering's list.
	guestCreateAttempts = 5

	// The unique indexes a guest write can violate; matching the
	// constraint name tells a duplicate account from a duplicate password.
	accountUniqueIndex  = "uq_gathering_guests_gathering_id_account"
	passwordUniqueIndex = "uq_gathering_guests_gathering_id_password"
)

// registerGuestRoutes mounts the guest template download route. The page
// routes themselves are served by the React SPA shell (see Register in
// gatherings.go) and the data routes live under /api (registerGuestAPIRoutes).
func (h *Handler) registerGuestRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/guests/import/template", h.guestsImportTemplate)
}

// The two values of the guest list's 簽到狀態 search filter.
const (
	guestStatusCheckedIn    = "checked-in"
	guestStatusNotCheckedIn = "not-checked-in"
)

// guestFilter is the guest list's search: a substring of the check-in
// account and/or a check-in state, read from the page's query string.
type guestFilter struct {
	Query  string
	Status string
}

// guestFilterFrom reads the list's search from the request. An unknown
// status is ignored rather than answered with an error: it is a filter, and
// the page always shows a list.
func guestFilterFrom(r *http.Request) guestFilter {
	q := r.URL.Query()
	f := guestFilter{Query: strings.TrimSpace(q.Get("q"))}
	switch q.Get("status") {
	case guestStatusCheckedIn, guestStatusNotCheckedIn:
		f.Status = q.Get("status")
	}
	return f
}

// active reports whether the filter narrows the list at all.
func (f guestFilter) active() bool {
	return f.Query != "" || f.Status != ""
}

// apply adds the filter's conditions to a guest query. The account match is
// a case-insensitive substring so a host can type "wang" for "WANG01".
func (f guestFilter) apply(tx *gorm.DB) *gorm.DB {
	if f.Query != "" {
		tx = tx.Where(`LOWER(account) LIKE ? ESCAPE '\'`, "%"+escapeLike(strings.ToLower(f.Query))+"%")
	}
	switch f.Status {
	case guestStatusCheckedIn:
		tx = tx.Where("checkin_at IS NOT NULL")
	case guestStatusNotCheckedIn:
		tx = tx.Where("checkin_at IS NULL")
	}
	return tx
}

// escapeLike escapes the LIKE wildcards so a host searching for "50%" or
// "a_b" matches them literally.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ownedGuest loads the guest addressed by the route for the pages still
// rendered from templates (座位安排), provided it belongs to the given
// gathering. A missing or foreign ID is a plain 404 so the response does
// not reveal whether the guest exists.
func (h *Handler) ownedGuest(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (*model.Guest, bool) {
	id, err := uuid.Parse(r.PathValue("guestID"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var guest model.Guest
	err = h.db.WithContext(r.Context()).First(&guest, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &guest, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
	default:
		h.serverError(w, r, acc)
	}
	return nil, false
}

// dupAccountMsg and dupPasswordMsg are the messages for an account or
// password already claimed by another guest of the same gathering.
const (
	dupAccountMsg  = "此帳號已經被這場活動的其他賓客使用，請換一組。"
	dupPasswordMsg = "此密碼已經被這場活動的其他賓客使用，請換一組。"
)

// uniqueConstraint returns the name of the unique constraint err
// violated, or "" when err is nil or not a unique violation. Guest writes
// can hit the (gathering_id, account) and (gathering_id, password)
// indexes.
func uniqueConstraint(err error) string {
	return database.UniqueConstraint(err)
}

// isForeignKeyViolation reports whether err is a foreign-key violation. A
// guest import hits it when a table it resolved is deleted between
// validation and the batch insert.
func isForeignKeyViolation(err error) bool {
	return database.IsForeignKeyViolation(err)
}

// guestForm 同時保留表單原值與驗證後的座位人數。
type guestForm struct {
	Name        string
	Account     string
	Password    string
	PersonCount string
	personCount int
}

// parseGuestForm reads and validates the create/edit form. It returns
// the form (always, for re-rendering) and a user-facing error message,
// empty when the submission is valid. A blank account or password is
// valid: create generates codes, edit keeps the stored ones.
func parseGuestForm(r *http.Request) (guestForm, string) {
	var f guestForm
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.Account = strings.TrimSpace(r.FormValue("account"))
	f.Password = strings.TrimSpace(r.FormValue("password"))
	f.PersonCount = strings.TrimSpace(r.FormValue("person_count"))
	if f.PersonCount == "" {
		f.PersonCount = "1"
	}

	if f.Name == "" {
		return f, "請輸入賓客姓名。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "賓客姓名不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.Account) > maxNameRunes {
		return f, "簽到帳號不得超過 255 字。"
	}
	if utf8.RuneCountInString(f.Password) > maxNameRunes {
		return f, "簽到密碼不得超過 255 字。"
	}
	var msg string
	f.personCount, msg = parseGuestPersonCount(f.PersonCount)
	return f, msg
}

// parseGuestPersonCount 供表單與匯入共用；留空為 1，其餘須為正整數。
func parseGuestPersonCount(raw string) (int, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 1, ""
	}
	count, err := strconv.Atoi(raw)
	if err != nil || count < 1 {
		return 0, "人數須為大於或等於 1 的整數。"
	}
	return count, ""
}

// randomCode draws one generated account, check-in code or check-in
// key of the given length. Bytes at or above the largest multiple of the
// charset size are rejected so the modulo mapping stays uniform.
func randomCode(length int) (string, error) {
	limit := 256 - 256%len(guestCodeCharset)
	code := make([]byte, length)
	buf := make([]byte, length)
	for {
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		uniform := true
		for i, b := range buf {
			if int(b) >= limit {
				uniform = false
				break
			}
			code[i] = guestCodeCharset[int(b)%len(guestCodeCharset)]
		}
		if uniform {
			return string(code), nil
		}
	}
}
