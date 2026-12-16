# gatherings 前端

Gatherings 的前後端分離前端專案，使用 React、TypeScript、Vite，套件以 pnpm 管理。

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

目前僅建立專案骨架，既有頁面仍由 Go 後端以 server-rendered HTML 提供。
