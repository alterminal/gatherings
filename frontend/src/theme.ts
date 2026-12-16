// 主題：跟隨系統 → 淺色 → 深色 → 跟隨系統，選擇存在 localStorage 的
// gatherings-theme（與 Go 頁面共用同一個鍵與 data-theme 屬性）。
import { useCallback, useEffect, useState } from 'react'

export type ThemeChoice = 'auto' | 'light' | 'dark'

const KEY = 'gatherings-theme'
const DARK_QUERY = '(prefers-color-scheme: dark)'

const icons: Record<ThemeChoice, string> = { auto: '◐', light: '☀', dark: '☾' }
const names: Record<ThemeChoice, string> = { auto: '跟隨系統', light: '淺色', dark: '深色' }

export function themeIcon(choice: ThemeChoice): string {
  return icons[choice]
}

export function themeTitle(choice: ThemeChoice): string {
  return `切換主題：跟隨系統 → 淺色 → 深色（目前：${names[choice]}）`
}

function readChoice(): ThemeChoice {
  try {
    const value = localStorage.getItem(KEY)
    if (value === 'light' || value === 'dark') {
      return value
    }
  } catch {
    // localStorage 不可用時跟隨系統。
  }
  return 'auto'
}

function systemPrefersDark(): boolean {
  return typeof window.matchMedia === 'function' && window.matchMedia(DARK_QUERY).matches
}

function apply(choice: ThemeChoice): void {
  const dark = choice === 'dark' || (choice === 'auto' && systemPrefersDark())
  document.documentElement.setAttribute('data-theme', dark ? 'dark' : 'light')
}

export function useTheme(): [ThemeChoice, () => void] {
  const [choice, setChoice] = useState<ThemeChoice>(readChoice)

  useEffect(() => {
    apply(choice)
    if (choice !== 'auto') {
      return
    }
    const media = window.matchMedia(DARK_QUERY)
    const onChange = () => apply('auto')
    media.addEventListener('change', onChange)
    return () => media.removeEventListener('change', onChange)
  }, [choice])

  const cycle = useCallback(() => {
    setChoice((current) => {
      const next: ThemeChoice = current === 'auto' ? 'light' : current === 'light' ? 'dark' : 'auto'
      try {
        if (next === 'auto') {
          localStorage.removeItem(KEY)
        } else {
          localStorage.setItem(KEY, next)
        }
      } catch {
        // 寫不進 localStorage 時仍切換本次瀏覽的主題。
      }
      return next
    })
  }, [])

  return [choice, cycle]
}
