# gatherings 前端

Gatherings 的前後端分離前端專案，使用 React、TypeScript、Vite，套件以 pnpm 管理，樣式使用 Tailwind CSS。

## 樣式（Tailwind CSS）

- 透過 `@tailwindcss/vite` 外掛整合，設定在 `vite.config.ts`
- `src/index.css` 只有一行 `@import 'tailwindcss';`，樣式直接寫在元件的 `className` 使用工具類別
- 深色模式跟隨作業系統偏好，以 `dark:` 變體撰寫（例如 `text-gray-900 dark:text-gray-50`）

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
