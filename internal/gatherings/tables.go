package gatherings

// Table (桌) management helpers: parsing and validating the single and
// batch forms. The pages themselves are part of the React front end; the
// JSON API lives in api_manage.go.

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

// maxSeats is the upper bound on a table's seat count. It stays well
// below the int4 column range so a syntactically valid form can never
// overflow at the database and surface as a 500.
const maxSeats = 9999

// numberToken marks where a table's ordinal goes in the batch name
// template: "第{n}桌" renders as 第1桌, 第2桌, …
const numberToken = "{n}"

// defaultTableTemplate prefills the batch form with the common shape.
const defaultTableTemplate = "第{n}桌"

// maxBatchTables bounds one batch submission so a mistyped 桌數 cannot
// mint thousands of rows in a single request.
const maxBatchTables = 100

// tableForm is one parsed table submission. Invalid submissions keep
// their raw field strings so the form can be re-rendered with the user's
// input.
type tableForm struct {
	Name     string
	Seats    string
	Position string
	seats    int
	position *int
}

// parseTableForm reads and validates the create/edit form. It returns
// the form (always, for re-rendering) and a user-facing error message,
// empty when the submission is valid.
func parseTableForm(r *http.Request) (tableForm, string) {
	var f tableForm
	f.Name = strings.TrimSpace(r.FormValue("name"))
	f.Seats = strings.TrimSpace(r.FormValue("seats"))
	f.Position = strings.TrimSpace(r.FormValue("position"))

	if f.Name == "" {
		return f, "請輸入桌次名稱。"
	}
	if utf8.RuneCountInString(f.Name) > maxNameRunes {
		return f, "桌次名稱不得超過 255 字。"
	}
	if f.Seats == "" {
		return f, "請輸入座位數。"
	}
	seats, err := strconv.Atoi(f.Seats)
	if err != nil || seats < 1 {
		return f, "座位數必須是 1 以上的整數。"
	}
	if seats > maxSeats {
		return f, "座位數不得超過 9999。"
	}
	f.seats = seats

	if f.Position != "" {
		pos, err := strconv.Atoi(f.Position)
		if err != nil || pos < 0 {
			return f, "順序必須是 0 以上的整數。"
		}
		f.position = &pos
	}
	return f, ""
}

// batchTableForm is one parsed batch table submission. Invalid
// submissions keep their raw field strings so the form can be re-rendered
// with the user's input.
type batchTableForm struct {
	Template string
	Count    string
	Seats    string
	Start    string
	count    int
	seats    int
	start    int
}

// parseBatchTableForm reads and validates the batch create form. It
// returns the form (always, for re-rendering) and a user-facing error
// message, empty when the submission is valid.
func parseBatchTableForm(r *http.Request) (batchTableForm, string) {
	var f batchTableForm
	f.Template = strings.TrimSpace(r.FormValue("template"))
	f.Count = strings.TrimSpace(r.FormValue("count"))
	f.Seats = strings.TrimSpace(r.FormValue("seats"))
	f.Start = strings.TrimSpace(r.FormValue("start"))

	if f.Template == "" {
		return f, "請輸入名稱範本。"
	}
	if utf8.RuneCountInString(f.Template) > maxNameRunes {
		return f, "名稱範本不得超過 255 字。"
	}
	if !strings.Contains(f.Template, numberToken) {
		return f, "名稱範本需包含 {n}（會替換為桌次編號），例如：第{n}桌。"
	}
	if f.Count == "" {
		return f, "請輸入桌數。"
	}
	count, err := strconv.Atoi(f.Count)
	if err != nil || count < 1 {
		return f, "桌數必須是 1 以上的整數。"
	}
	if count > maxBatchTables {
		return f, "單次最多建立 100 桌。"
	}
	f.count = count
	if f.Seats == "" {
		return f, "請輸入每桌座位數。"
	}
	seats, err := strconv.Atoi(f.Seats)
	if err != nil || seats < 1 {
		return f, "座位數必須是 1 以上的整數。"
	}
	if seats > maxSeats {
		return f, "座位數不得超過 9999。"
	}
	f.seats = seats
	start := 1
	if f.Start != "" {
		start, err = strconv.Atoi(f.Start)
		if err != nil || start < 1 {
			return f, "起始編號必須是 1 以上的整數。"
		}
	}
	f.start = start
	// The largest ordinal renders the longest name (its digits only
	// grow), so checking it covers the whole batch.
	if utf8.RuneCountInString(batchTableName(f.Template, start+count-1)) > maxNameRunes {
		return f, "產生的桌次名稱不得超過 255 字。"
	}
	return f, ""
}

// batchTableName renders the batch name template for one ordinal.
func batchTableName(template string, n int) string {
	return strings.ReplaceAll(template, numberToken, strconv.Itoa(n))
}
