// 應用程式入口與路由表：只負責已遷移到 React 的頁面；其餘頁面仍由 Go
// 樣板提供，從 React 連過去時是一般整頁導覽。
import { useEffect, useState } from 'react'
import { api, errorMessage } from './api'
import type { Session } from './api'
import { Link } from './router'
import { useRouter } from './navigation'
import { LandingPage } from './pages/LandingPage'
import { GatheringsPage } from './pages/GatheringsPage'
import { GatheringFormPage } from './pages/GatheringFormPage'
import { DashboardPage } from './pages/DashboardPage'
import { ImagesPage } from './pages/ImagesPage'
import { TablesPage } from './pages/TablesPage'
import { TableFormPage } from './pages/TableFormPage'
import { TableBatchPage } from './pages/TableBatchPage'
import { GuestsPage } from './pages/GuestsPage'
import { GuestFormPage } from './pages/GuestFormPage'
import { GuestImportPage } from './pages/GuestImportPage'
import { cardClass, subClass } from './ui'

const gatheringPath =
  /^\/gatherings\/([0-9a-fA-F-]+)\/(edit|dashboard|images|tables|tables\/new|tables\/batch|guests|guests\/new|guests\/import)$/
const tableEditPath = /^\/gatherings\/([0-9a-fA-F-]+)\/tables\/([0-9a-fA-F-]+)\/edit$/
const guestEditPath = /^\/gatherings\/([0-9a-fA-F-]+)\/guests\/([0-9a-fA-F-]+)\/edit$/

type SessionState =
  | { status: 'loading' }
  | { status: 'ready'; session: Session }
  | { status: 'error'; message: string }

function App() {
  const { path, navigate } = useRouter()
  const [state, setState] = useState<SessionState>({ status: 'loading' })

  useEffect(() => {
    let cancelled = false
    api
      .session()
      .then((session) => {
        if (!cancelled) {
          setState({ status: 'ready', session })
        }
      })
      .catch((err: unknown) => {
        if (!cancelled) {
          setState({ status: 'error', message: errorMessage(err) })
        }
      })
    return () => {
      cancelled = true
    }
  }, [])

  // 未登入者一律導向 /landing；已登入者在 /landing 導回我的活動。
  useEffect(() => {
    if (state.status !== 'ready') {
      return
    }
    if (path === '/landing') {
      if (state.session.signedIn) {
        navigate('/', { replace: true })
      }
      return
    }
    if (!state.session.signedIn) {
      navigate('/landing', { replace: true })
    }
  }, [state, path, navigate])

  useEffect(() => {
    if (path === '/landing') {
      document.title = 'Gatherings · 活動現場工具'
    }
  }, [path])

  if (state.status === 'loading') {
    return (
      <div className="flex min-h-svh items-center justify-center bg-neutral-100 dark:bg-neutral-950">
        <p className="text-sm text-neutral-500 dark:text-neutral-400">載入中…</p>
      </div>
    )
  }

  if (state.status === 'error' && path !== '/landing') {
    return (
      <div className="flex min-h-svh items-center justify-center bg-neutral-100 p-4 dark:bg-neutral-950">
        <div className={`${cardClass} max-w-md text-center`}>
          <p className="text-base font-semibold">無法取得登入狀態</p>
          <p className={`${subClass} mb-4`}>{state.message}</p>
          <button
            type="button"
            className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white"
            onClick={() => window.location.reload()}
          >
            重新整理
          </button>
        </div>
      </div>
    )
  }

  if (path === '/landing') {
    return <LandingPage />
  }

  if (state.status !== 'ready' || !state.session.signedIn) {
    return null
  }

  const session = state.session

  if (path === '/' || path === '/gatherings') {
    return <GatheringsPage session={session} />
  }

  if (path === '/gatherings/new') {
    return <GatheringFormPage session={session} gatheringId={null} />
  }

  const tableEdit = tableEditPath.exec(path)
  if (tableEdit) {
    const [, id, tableId] = tableEdit
    return <TableFormPage session={session} gatheringId={id} tableId={tableId} />
  }

  const guestEdit = guestEditPath.exec(path)
  if (guestEdit) {
    const [, id, guestId] = guestEdit
    return <GuestFormPage session={session} gatheringId={id} guestId={guestId} />
  }

  const match = gatheringPath.exec(path)
  if (match) {
    const [, id, page] = match
    if (page === 'edit') {
      return <GatheringFormPage session={session} gatheringId={id} />
    }
    if (page === 'images') {
      return <ImagesPage session={session} gatheringId={id} />
    }
    if (page === 'tables') {
      return <TablesPage session={session} gatheringId={id} />
    }
    if (page === 'tables/new') {
      return <TableFormPage session={session} gatheringId={id} tableId={null} />
    }
    if (page === 'tables/batch') {
      return <TableBatchPage session={session} gatheringId={id} />
    }
    if (page === 'guests') {
      return <GuestsPage session={session} gatheringId={id} />
    }
    if (page === 'guests/new') {
      return <GuestFormPage session={session} gatheringId={id} guestId={null} />
    }
    if (page === 'guests/import') {
      return <GuestImportPage session={session} gatheringId={id} />
    }
    return <DashboardPage session={session} gatheringId={id} />
  }

  return (
    <div className="flex min-h-svh items-center justify-center bg-neutral-100 p-4 dark:bg-neutral-950">
      <div className={`${cardClass} max-w-md text-center`}>
        <p className="text-base font-semibold">找不到這個頁面</p>
        <p className={`${subClass} mb-4`}>網址可能已變更，或這個頁面尚未遷移。</p>
        <Link
          href="/gatherings"
          className="inline-flex rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white dark:bg-indigo-300 dark:text-neutral-950"
        >
          回到我的活動
        </Link>
      </div>
    </div>
  )
}

export default App
