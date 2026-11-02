# 嘉賓分配桌次（座位安排頁）實作計畫

## Context

`gatherings` 已有桌次管理與賓客管理（皆依 `ownedGathering` 做擁有權隔離），但賓客與桌次之間沒有關聯。本次新增「座位安排」功能：主辦方在一個獨立頁面把賓客指派到桌次。已與使用者確認的兩個決策：

1. **介面**：獨立座位安排頁 `GET /gatherings/{id}/seating`（不是在賓客表單加下拉）。
2. **座位數**：僅為參考值 — 允許超額入座，頁面以紅字提示，不阻擋儲存。

## 資料模型

**`internal/model/guest.go`** — `Guest` 新增欄位（沿用 `Gathering Gathering gorm:"constraint:OnDelete:CASCADE"` 的既有寫法）：

```go
// TableID is the table the guest is seated at; nil while the guest waits
// in the seating page's unseated pool. Deleting the table nulls the
// column — the guest survives, back in the pool — rather than cascading.
TableID *uuid.UUID `gorm:"type:uuid" json:"table_id"`
Table   Table      `gorm:"constraint:OnDelete:SET NULL" json:"-"`
```

GORM 由欄位名自動推導 FK `TableID`；`AutoMigrate`（`cmd/server/main.go` 已含 Guest）自動加欄位與 FK，無需其他 migration。跨資料列不變量（桌次必須屬於同一場活動）由 handler 驗證，Postgres FK 無法表達。

## 路由與 handler

**新增 `internal/gatherings/seating.go`** — 風格對稱於 `guests.go`／`tables.go`：

- `registerSeatingRoutes` 掛在 `Register()`（gatherings.go:43）：`GET /gatherings/{id}/seating`、`POST /gatherings/{id}/seating/{guestID}`
- **GET**：`requireAccount` → `ownedGathering` → 載入桌次（`position ASC, created_at ASC`，同 listTables）與賓客（`created_at ASC`，同 listGuests），在 Go 端按 `TableID` 分組，組出每桌賓客、未入座池、`Overfull` 旗標（入座數 > 座位數）與 `已入座 X / Y 位賓客` 統計
- **POST**：`ownedGuest`（重用既有 helper）→ 解析 `table_id` 表單值：空字串 = 取消入座（設 NULL）；非法 UUID → 404；合法 UUID 以 `First(&tbl, "id = ? AND gathering_id = ?", …)` 限定本場活動，查無 → 404（不洩漏存在性，同既有模式）→ `Update("table_id", …)` → 303 回座位頁。不做人數上限檢查

## View 與模板

**`internal/web/web.go`** — `pages` 清單加 `"seating"`；新增型別：

```go
SeatedTable{Table model.Table; Guests []model.Guest; Overfull bool}
SeatingView{Nav; Gathering model.Gathering; Tables []SeatedTable; Unseated []model.Guest; SeatedCount int}
```

**新增 `templates/seating.html`**：
- 頂部：座位安排標題、活動名、`已入座 X / Y 位賓客`
- 各桌區塊（grid 排版）：桌名、`X/Y 座`（超額時紅字＋「超額」字樣）、桌上每位賓客一行 = 姓名 + 內嵌 form（`select name="table_id"` 含「未入座」與全部桌次 + 「移桌」按鈕）
- 底部「未入座（N）」池：同樣的行版面，select 預設未入座 + 「入座」按鈕
- 空狀態：無桌次 → 連去 `/tables/new`；無賓客 → 連去賓客管理

**`templates/layout.html`** — 追加 `.card.widest { max-width: 860px }`、桌次區塊 grid、`.seat-count` 徽章與超額紅字樣式（重用 `--danger-*` 變數與既有按鈕 class）。

**`templates/gatherings.html`** — 每列 row-actions 加「座位安排」連結（桌次管理、賓客管理之後）。
**`templates/tables.html`** — list-head 加「座位安排」ghost 連結；刪除 confirm 文字改為提示「已入座的賓客會回到未入座名單」。

## 測試

**`internal/model/guest_test.go`** 追加：指派桌次後 `TableID` 持久化；刪除桌次後賓客仍在且 `TableID` 為 NULL（SET NULL）。

**新增 `internal/gatherings/seating_test.go`**（重用 `newServer`/`signIn`/`get`/`post` helpers）：
- 未登入 → 303 `/login`
- 頁面渲染：桌次依 position 排序、各桌賓客與 `X/Y 座`、未入座池、`已入座 X / Y`、他場活動的桌/賓客不外洩、「登出」在 nav（防模板缺 Nav 截斷）
- POST 指派 / 取消入座（`table_id=""`）→ 303 回座位頁且 DB 值正確
- 404：非法 UUID、他場桌次、他場賓客、外帳號存取
- 超額允許：座位數 1 的桌已坐 1 人再指派第 2 人 → 303 且入座；頁面含「超額」提示

## 其他

- **README.md** 功能表加列：`座位安排 | ✅ 已完成 | 座位安排頁將賓客指派至桌次，顯示各桌入座人數與超額提示，未入座賓客集中管理；刪除桌次時賓客回到未入座`
- 不新增外部依賴（無 GOPROXY 問題）

## 驗證

1. `go vet ./...`、`gofmt -l .`
2. `go test ./...`（連本地 docker postgres `gatherings_test`，不可用時自動 skip）
3. 起 server 對 `gatherings_dev`，以瀏覽器（seed cookie 免 OIDC 流程）走一遍：進座位安排頁 → 未入座賓客選桌入座 → 移桌 → 取消入座 → 超額紅字提示；`README` 對照新列
