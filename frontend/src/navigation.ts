// 前端路由的 context 與 hook（與元件檔分開，讓 Fast Refresh 只處理元件）。
import { createContext, useContext } from 'react'

export interface RouterValue {
  path: string
  navigate: (to: string, options?: { replace?: boolean }) => void
}

export const RouterContext = createContext<RouterValue | null>(null)

export function useRouter(): RouterValue {
  const value = useContext(RouterContext)
  if (!value) {
    throw new Error('useRouter must be used inside <Router>')
  }
  return value
}
