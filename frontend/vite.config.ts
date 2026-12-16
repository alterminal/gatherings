import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  build: {
    // dist/.gitkeep 必須保留：Go 以 go:embed 內嵌 dist/，即使尚未建置前端
    // 也要能編譯（伺服器屆時顯示建置提示頁）。不自動清空輸出目錄，舊的
    // 雜湊檔名資產不影響 index.html 的引用。
    emptyOutDir: false,
  },
})
