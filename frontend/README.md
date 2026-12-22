# gatherings 前端

Gatherings 的前後端分離前端專案，使用 React、TypeScript、Vite，路由使用 react-router（`BrowserRouter` 與 `Routes`／`Route`，連結用 `Link`、程式導覽用 `useNavigate`），套件以 pnpm 管理，樣式使用 Tailwind CSS。

## 樣式（Tailwind CSS）

- 透過 `@tailwindcss/vite` 外掛整合，設定在 `vite.config.ts`
- `src/index.css` 只有 `@import 'tailwindcss';` 與深色模式變體，樣式直接寫在元件的 `className` 使用工具類別
- 深色模式以 `html[data-theme="dark"]` 驅動（`src/index.css` 的 `@custom-variant`）：`index.html` 的前置腳本與 `src/theme.ts` 會依站內記住的選擇（localStorage 的 `gatherings-theme`，與 Go 頁面共用）或系統偏好設定 `data-theme`，元件以 `dark:` 變體撰寫（例如 `text-neutral-900 dark:text-neutral-100`）

## 前置需求

- Node.js 26+
- pnpm 12+（`npm install -g pnpm`）

## 指令

```bash
cd frontend
pnpm install     # 安裝套件
pnpm dev         # 啟動開發伺服器（預設 http://localhost:5173）
pnpm build       # 型別檢查並建置正式版（輸出到 dist/）
pnpm preview     # 預覽建置結果
pnpm lint        # 執行程式碼檢查（Oxlint）
```

目前由 React 實作的頁面：登入首頁 `/landing`、我的活動 `/` 與 `/gatherings`、活動建立／編輯表單 `/gatherings/new` 與 `/gatherings/{id}/edit`、現場總覽 `/gatherings/{id}/dashboard`、活動圖片 `/gatherings/{id}/images`、桌次管理（列表、新增、批量新增與編輯 `/gatherings/{id}/tables...`）、賓客管理（列表、新增／編輯與匯入 `/gatherings/{id}/guests...`）、賓客群組（列表、新增／編輯、管理成員 `/gatherings/{id}/groups...`）、座位安排 `/gatherings/{id}/seating`、禮物登記（列表、新增／編輯 `/gatherings/{id}/gifts...`）、獎品管理（列表、新增／編輯與匯入 `/gatherings/{id}/prizes...`）與測試數據 `/gatherings/{id}/testdata`，資料來自 Go 後端的 `/api/...` JSON。其餘頁面（大屏、抽獎控制、簽到 QR、活動匯入、登入頁與賓客自助簽到頁）仍由 Go 後端以 server-rendered HTML 提供，從 React 連過去時是一般整頁導覽。

`pnpm build` 輸出到 `frontend/dist`，Go 伺服器以 `go:embed` 內嵌（`frontend/embed.go`）並直接提供：`index.html` 走 SPA 路由、`/assets/` 是帶雜湊檔名的靜態檔。`dist/.gitkeep` 讓尚未建置前端的環境也能 `go build`（此時頁面顯示請先建置的提示）。本機開發流程：`pnpm build` 後回倉庫根目錄 `go run ./cmd/server`，開啟 `http://localhost:3000`；`vite.config.ts` 設 `emptyOutDir: false` 以保留 `.gitkeep`。Dockerfile 有獨立的 node 建置階段產生 `dist` 再交給 Go 編譯。
