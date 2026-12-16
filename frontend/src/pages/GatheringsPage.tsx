// 我的活動（/ 與 /gatherings）：列出帳號自己的活動，進入現場總覽或建立新活動。
import { useEffect, useState } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GatheringSummary, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from '../router'
import { alertClass, btnGhost, btnInline, cardClass, listHeadClass, subClass } from '../ui'

type LoadState =
  | { status: 'loading' }
  | { status: 'ready'; gatherings: GatheringSummary[] }
  | { status: 'error'; message: string }

export function GatheringsPage({ session }: { session: Session }) {
  const [state, setState] = useState<LoadState>({ status: 'loading' })

  useEffect(() => {
    document.title = '我的活動 · Gatherings'
    let cancelled = false
    api
      .listGatherings()
      .then((data) => {
        if (!cancelled) {
          setState({ status: 'ready', gatherings: data.gatherings })
        }
      })
      .catch((err: unknown) => {
        if (cancelled) {
          return
        }
        if (err instanceof ApiError && err.status === 401) {
          window.location.assign('/landing')
          return
        }
        setState({ status: 'error', message: errorMessage(err) })
      })
    return () => {
      cancelled = true
    }
  }, [])

  return (
    <AppShell session={session} active="home">
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">我的活動</h1>
            <p className={subClass}>建立並管理你的活動；賓客簽到與抽獎功能將陸續加入。</p>
          </div>
          <div className="flex items-center gap-2">
            <a className={btnGhost} href="/gatherings/import">
              匯入活動
            </a>
            <Link href="/gatherings/new" className={btnInline}>
              + 建立活動
            </Link>
          </div>
        </div>

        {state.status === 'loading' && (
          <p className={subClass}>載入中…</p>
        )}

        {state.status === 'error' && (
          <div className={alertClass} role="alert">
            {state.message}
          </div>
        )}

        {state.status === 'ready' && state.gatherings.length > 0 && (
          <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
            {state.gatherings.map((gathering) => (
              <li key={gathering.id}>
                <Link
                  href={`/gatherings/${gathering.id}/dashboard`}
                  className="flex items-center gap-4 rounded-xl px-3 py-4 transition-colors hover:bg-neutral-50 dark:hover:bg-neutral-800/60"
                >
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-base font-semibold">{gathering.name}</span>
                    <span className="mt-0.5 block text-sm text-neutral-500 dark:text-neutral-400">
                      {gathering.schedule}
                    </span>
                    {gathering.description && (
                      <span className="mt-1 block text-sm text-neutral-600 dark:text-neutral-300">
                        {gathering.description}
                      </span>
                    )}
                  </span>
                  <span className={`${btnInline} shrink-0`}>選擇活動</span>
                </Link>
              </li>
            ))}
          </ul>
        )}

        {state.status === 'ready' && state.gatherings.length === 0 && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何活動</p>
            <p className={`${subClass} mb-5`}>建立第一場活動，之後就能開放賓客簽到與抽獎。</p>
            <Link href="/gatherings/new" className={btnInline}>
              建立第一場活動
            </Link>
          </div>
        )}
      </div>
    </AppShell>
  )
}
