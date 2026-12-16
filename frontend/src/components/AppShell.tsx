// 已登入頁面的外框：桌機左側固定側邊欄、手機上方導覽列與抽屜，對應
// layout.html 的側邊欄。已遷移的頁面（我的活動、活動設定、現場總覽）以
// SPA 路由切換；尚未遷移的頁面維持一般 <a> 整頁導覽到 Go 樣板頁。
import { useState } from 'react'
import type { ReactNode } from 'react'
import type { Session } from '../api'
import { Link } from 'react-router'
import { cx, btnGhostCompact } from '../ui'
import { ThemeToggle } from './ThemeToggle'

export interface NavGathering {
  id: string
  name: string
}

interface AppShellProps {
  session: Session
  active: 'home' | 'dashboard' | 'edit' | 'images' | 'tables' | 'guests' | 'groups' | 'seating' | 'gifts'
  gathering?: NavGathering
  children: ReactNode
}

const sideLinkBase = 'block rounded-lg px-3 py-2 text-sm font-medium transition-colors'
const sideLinkActive =
  'bg-indigo-50 text-indigo-700 dark:bg-indigo-400/15 dark:text-indigo-300'
const sideLinkIdle =
  'text-neutral-700 hover:bg-neutral-100 dark:text-neutral-300 dark:hover:bg-neutral-800'

function SideLink({
  href,
  active,
  children,
  onNavigate,
}: {
  href: string
  active: boolean
  children: ReactNode
  onNavigate: () => void
}) {
  return (
    <Link
      to={href}
      className={cx(sideLinkBase, active ? sideLinkActive : sideLinkIdle)}
      aria-current={active ? 'page' : undefined}
      onClick={onNavigate}
    >
      {children}
    </Link>
  )
}

function SideAnchor({
  href,
  children,
  onNavigate,
}: {
  href: string
  children: ReactNode
  onNavigate: () => void
}) {
  return (
    <a href={href} className={cx(sideLinkBase, sideLinkIdle)} onClick={onNavigate}>
      {children}
    </a>
  )
}

export function AppShell({ session, active, gathering, children }: AppShellProps) {
  const [drawerOpen, setDrawerOpen] = useState(false)
  const closeDrawer = () => setDrawerOpen(false)

  return (
    <div className="min-h-svh bg-neutral-100 text-neutral-900 dark:bg-neutral-950 dark:text-neutral-100">
      {/* 手機上方導覽列 */}
      <div className="fixed inset-x-0 top-0 z-30 flex h-14 items-center gap-3 border-b border-neutral-200 bg-white px-4 md:hidden dark:border-neutral-800 dark:bg-neutral-900">
        <button
          type="button"
          className="rounded-lg px-2 py-1 text-xl leading-none hover:bg-neutral-100 dark:hover:bg-neutral-800"
          aria-label="開啟導覽選單"
          onClick={() => setDrawerOpen(true)}
        >
          ☰
        </button>
        <Link to="/" className="text-lg font-bold tracking-tight">
          Gatherings
        </Link>
      </div>

      {drawerOpen && (
        <button
          type="button"
          className="fixed inset-0 z-30 bg-black/40 md:hidden"
          aria-label="關閉導覽選單"
          onClick={closeDrawer}
        />
      )}

      <aside
        className={cx(
          'fixed inset-y-0 left-0 z-40 flex w-60 flex-col border-r border-neutral-200 bg-white transition-transform dark:border-neutral-800 dark:bg-neutral-900',
          drawerOpen ? 'translate-x-0' : '-translate-x-full md:translate-x-0',
        )}
      >
        <div className="px-4 py-4">
          <Link to="/" className="text-lg font-bold tracking-tight" onClick={closeDrawer}>
            Gatherings
          </Link>
        </div>
        <nav className="flex-1 space-y-0.5 overflow-y-auto px-2 pb-4">
          <SideLink href="/gatherings" active={active === 'home'} onNavigate={closeDrawer}>
            我的活動
          </SideLink>
          {gathering && (
            <div className="mt-3">
              <span
                className="block truncate px-3 py-1 text-xs font-semibold text-neutral-500 dark:text-neutral-400"
                title={gathering.name}
              >
                {gathering.name}
              </span>
              <SideLink
                href={`/gatherings/${gathering.id}/dashboard`}
                active={active === 'dashboard'}
                onNavigate={closeDrawer}
              >
                現場總覽
              </SideLink>
              <SideLink
                href={`/gatherings/${gathering.id}/edit`}
                active={active === 'edit'}
                onNavigate={closeDrawer}
              >
                活動設定
              </SideLink>
              <SideLink
                href={`/gatherings/${gathering.id}/images`}
                active={active === 'images'}
                onNavigate={closeDrawer}
              >
                活動圖片
              </SideLink>
              <SideLink
                href={`/gatherings/${gathering.id}/tables`}
                active={active === 'tables'}
                onNavigate={closeDrawer}
              >
                桌次管理
              </SideLink>
              <SideLink
                href={`/gatherings/${gathering.id}/guests`}
                active={active === 'guests'}
                onNavigate={closeDrawer}
              >
                賓客管理
              </SideLink>
              <SideLink
                href={`/gatherings/${gathering.id}/groups`}
                active={active === 'groups'}
                onNavigate={closeDrawer}
              >
                群組管理
              </SideLink>
              <SideLink
                href={`/gatherings/${gathering.id}/seating`}
                active={active === 'seating'}
                onNavigate={closeDrawer}
              >
                座位安排
              </SideLink>
              <SideLink
                href={`/gatherings/${gathering.id}/gifts`}
                active={active === 'gifts'}
                onNavigate={closeDrawer}
              >
                禮物登記
              </SideLink>
              <SideAnchor href={`/gatherings/${gathering.id}/prizes`} onNavigate={closeDrawer}>
                獎品管理
              </SideAnchor>
              <SideAnchor href={`/gatherings/${gathering.id}/testdata`} onNavigate={closeDrawer}>
                測試數據
              </SideAnchor>
            </div>
          )}
        </nav>
        <div className="flex items-center gap-1.5 border-t border-neutral-200 px-3 py-3 dark:border-neutral-800">
          <span
            className="min-w-0 flex-1 truncate text-xs text-neutral-500 dark:text-neutral-400"
            title={session.label}
          >
            {session.label}
          </span>
          <ThemeToggle className={btnGhostCompact} />
          <form method="post" action="/logout">
            <button className={btnGhostCompact} type="submit">
              登出
            </button>
          </form>
        </div>
      </aside>

      <main className="pt-14 md:ml-60 md:pt-0">
        <div className="mx-auto w-full max-w-5xl p-4 md:p-6">{children}</div>
      </main>
    </div>
  )
}
