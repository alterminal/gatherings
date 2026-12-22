// 品牌圖標配置的迴歸測試：確認 favicon 已換成自訂圖標（不再是 Vite 預設
// 閃電），且前端入口、Logo 元件、頁面外框與登入首頁都有接上。
// 以 `pnpm test`（node --test）執行，只用 Node 內建模組，不新增相依。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')
const read = (rel) => readFileSync(join(root, rel), 'utf8')

test('public/favicon.svg 是自訂品牌圖標', () => {
  const svg = read('public/favicon.svg')
  assert.match(svg, /^<svg /, '應是以 <svg 開頭的 SVG 檔')
  assert.match(svg, /viewBox="0 0 48 48"/, '使用 48x48 的 viewBox')
  // 斷言結構特徵而非設計說明註解，日後調整註解文字不會誤報失敗。
  assert.match(svg, /<linearGradient\b/, '底色是漸層')
  assert.match(svg, /stop-color="#6366f1"/, '漸層起點是 indigo-500')
  assert.match(svg, /stop-color="#4338ca"/, '漸層終點是 indigo-700')
  assert.match(svg, /rx="10"/, '圓角方底')
  assert.ok(!svg.includes('#863bff'), '不得殘留 Vite 預設圖標的紫色')
})

test('index.html 連結 favicon', () => {
  assert.match(
    read('index.html'),
    /<link rel="icon" type="image\/svg\+xml" href="\/favicon\.svg" \/>/,
    'index.html 應以 /favicon.svg 作為站點圖標',
  )
})

test('Logo 元件與各頁面接上圖標', () => {
  assert.match(read('src/components/Logo.tsx'), /src="\/favicon\.svg"/, 'Logo 應沿用 favicon.svg')
  for (const rel of ['src/components/AppShell.tsx', 'src/pages/LandingPage.tsx']) {
    assert.match(read(rel), /<Logo\b/, `${rel} 應渲染 Logo 元件`)
  }
})
