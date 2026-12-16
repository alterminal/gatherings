// 輕量的前端路由：只用 History API，不引入額外相依套件。涵蓋已遷移到
// React 的頁面；其餘頁面仍是 Go 樣板，鏈結以一般 <a> 做整頁導覽。
import { useCallback, useEffect, useMemo, useState } from 'react'
import type { AnchorHTMLAttributes, MouseEvent, ReactNode } from 'react'
import { RouterContext, useRouter } from './navigation'

export function Router({ children }: { children: ReactNode }) {
  const [path, setPath] = useState(() => window.location.pathname)

  useEffect(() => {
    const onPop = () => setPath(window.location.pathname)
    window.addEventListener('popstate', onPop)
    return () => window.removeEventListener('popstate', onPop)
  }, [])

  const navigate = useCallback((to: string, options?: { replace?: boolean }) => {
    if (to === window.location.pathname) {
      return
    }
    if (options?.replace) {
      window.history.replaceState(null, '', to)
    } else {
      window.history.pushState(null, '', to)
    }
    setPath(to)
    window.scrollTo(0, 0)
  }, [])

  const value = useMemo(() => ({ path, navigate }), [path, navigate])

  return <RouterContext.Provider value={value}>{children}</RouterContext.Provider>
}

interface LinkProps extends AnchorHTMLAttributes<HTMLAnchorElement> {
  href: string
}

// Link 是站內 SPA 路由的鏈結；修飾鍵（開新分頁等）與 target 照瀏覽器預設。
export function Link({ href, onClick, children, ...rest }: LinkProps) {
  const { navigate } = useRouter()

  const handleClick = (event: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(event)
    if (event.defaultPrevented) {
      return
    }
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) {
      return
    }
    if (rest.target && rest.target !== '_self') {
      return
    }
    event.preventDefault()
    navigate(href)
  }

  return (
    <a href={href} {...rest} onClick={handleClick}>
      {children}
    </a>
  )
}
