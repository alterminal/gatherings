// 應用程式入口與路由表：使用 react-router 管理已遷移的頁面；其餘頁面仍由
// Go 樣板提供，從 React 連過去時是一般整頁導覽。
import { useEffect, useState } from 'react'
import { Link, Route, Routes, useLocation, useNavigate, useParams } from 'react-router'
import { api, errorMessage } from './api'
import type { Session } from './api'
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
import { GroupsPage } from './pages/GroupsPage'
import { GroupFormPage } from './pages/GroupFormPage'
import { GroupMembersPage } from './pages/GroupMembersPage'
import { SeatingPage } from './pages/SeatingPage'
import { GiftsPage } from './pages/GiftsPage'
import { GiftFormPage } from './pages/GiftFormPage'
import { PrizesPage } from './pages/PrizesPage'
import { PrizeFormPage } from './pages/PrizeFormPage'
import { PrizeImportPage } from './pages/PrizeImportPage'
import { TestDataPage } from './pages/TestDataPage'
import { cardClass, subClass } from './ui'

type SessionState =
  | { status: 'loading' }
  | { status: 'ready'; session: Session }
  | { status: 'error'; message: string }

function GatheringFormRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GatheringFormPage session={session} gatheringId={id ?? ''} />
}

function DashboardRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <DashboardPage session={session} gatheringId={id ?? ''} />
}

function ImagesRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <ImagesPage session={session} gatheringId={id ?? ''} />
}

function TablesRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <TablesPage session={session} gatheringId={id ?? ''} />
}

function TableNewRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <TableFormPage session={session} gatheringId={id ?? ''} tableId={null} />
}

function TableEditRoute({ session }: { session: Session }) {
  const { id, tid } = useParams()
  return <TableFormPage session={session} gatheringId={id ?? ''} tableId={tid ?? ''} />
}

function TableBatchRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <TableBatchPage session={session} gatheringId={id ?? ''} />
}

function GuestsRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GuestsPage session={session} gatheringId={id ?? ''} />
}

function GuestNewRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GuestFormPage session={session} gatheringId={id ?? ''} guestId={null} />
}

function GuestEditRoute({ session }: { session: Session }) {
  const { id, gid } = useParams()
  return <GuestFormPage session={session} gatheringId={id ?? ''} guestId={gid ?? ''} />
}

function GuestImportRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GuestImportPage session={session} gatheringId={id ?? ''} />
}

function GroupsRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GroupsPage session={session} gatheringId={id ?? ''} />
}

function GroupNewRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GroupFormPage session={session} gatheringId={id ?? ''} groupId={null} />
}

function GroupEditRoute({ session }: { session: Session }) {
  const { id, groupId } = useParams()
  return <GroupFormPage session={session} gatheringId={id ?? ''} groupId={groupId ?? ''} />
}

function GroupMembersRoute({ session }: { session: Session }) {
  const { id, groupId } = useParams()
  return <GroupMembersPage session={session} gatheringId={id ?? ''} groupId={groupId ?? ''} />
}

function SeatingRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <SeatingPage session={session} gatheringId={id ?? ''} />
}

function GiftsRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GiftsPage session={session} gatheringId={id ?? ''} />
}

function GiftNewRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <GiftFormPage session={session} gatheringId={id ?? ''} giftId={null} />
}

function GiftEditRoute({ session }: { session: Session }) {
  const { id, giftId } = useParams()
  return <GiftFormPage session={session} gatheringId={id ?? ''} giftId={giftId ?? ''} />
}

function PrizesRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <PrizesPage session={session} gatheringId={id ?? ''} />
}

function PrizeNewRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <PrizeFormPage session={session} gatheringId={id ?? ''} prizeId={null} />
}

function PrizeEditRoute({ session }: { session: Session }) {
  const { id, prizeId } = useParams()
  return <PrizeFormPage session={session} gatheringId={id ?? ''} prizeId={prizeId ?? ''} />
}

function PrizeImportRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <PrizeImportPage session={session} gatheringId={id ?? ''} />
}

function TestDataRoute({ session }: { session: Session }) {
  const { id } = useParams()
  return <TestDataPage session={session} gatheringId={id ?? ''} />
}

function NotFound() {
  return (
    <div className="flex min-h-svh items-center justify-center bg-neutral-100 p-4 dark:bg-neutral-950">
      <div className={`${cardClass} max-w-md text-center`}>
        <p className="text-base font-semibold">找不到這個頁面</p>
        <p className={`${subClass} mb-4`}>網址可能已變更，或這個頁面尚未遷移。</p>
        <Link
          to="/gatherings"
          className="inline-flex rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white dark:bg-indigo-300 dark:text-neutral-950"
        >
          回到我的活動
        </Link>
      </div>
    </div>
  )
}

function App() {
  const { pathname } = useLocation()
  const navigate = useNavigate()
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

  // 換頁時回到頂端，與原本路由器一致。
  useEffect(() => {
    window.scrollTo(0, 0)
  }, [pathname])

  // 未登入者一律導向 /landing；已登入者在 /landing 導回我的活動。
  useEffect(() => {
    if (state.status !== 'ready') {
      return
    }
    if (pathname === '/landing') {
      if (state.session.signedIn) {
        navigate('/', { replace: true })
      }
      return
    }
    if (!state.session.signedIn) {
      navigate('/landing', { replace: true })
    }
  }, [state, pathname, navigate])

  useEffect(() => {
    if (pathname === '/landing') {
      document.title = 'Gatherings · 活動現場工具'
    }
  }, [pathname])

  if (state.status === 'loading') {
    return (
      <div className="flex min-h-svh items-center justify-center bg-neutral-100 dark:bg-neutral-950">
        <p className="text-sm text-neutral-500 dark:text-neutral-400">載入中…</p>
      </div>
    )
  }

  if (state.status === 'error' && pathname !== '/landing') {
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

  if (pathname === '/landing') {
    return <LandingPage />
  }

  if (state.status !== 'ready' || !state.session.signedIn) {
    return null
  }

  const session = state.session

  return (
    <Routes>
      <Route path="/" element={<GatheringsPage session={session} />} />
      <Route path="/gatherings" element={<GatheringsPage session={session} />} />
      <Route
        path="/gatherings/new"
        element={<GatheringFormPage session={session} gatheringId={null} />}
      />
      <Route path="/gatherings/:id/edit" element={<GatheringFormRoute session={session} />} />
      <Route path="/gatherings/:id/dashboard" element={<DashboardRoute session={session} />} />
      <Route path="/gatherings/:id/images" element={<ImagesRoute session={session} />} />
      <Route path="/gatherings/:id/tables" element={<TablesRoute session={session} />} />
      <Route path="/gatherings/:id/tables/new" element={<TableNewRoute session={session} />} />
      <Route path="/gatherings/:id/tables/batch" element={<TableBatchRoute session={session} />} />
      <Route
        path="/gatherings/:id/tables/:tid/edit"
        element={<TableEditRoute session={session} />}
      />
      <Route path="/gatherings/:id/guests" element={<GuestsRoute session={session} />} />
      <Route
        path="/gatherings/:id/guests/new"
        element={<GuestNewRoute session={session} />}
      />
      <Route
        path="/gatherings/:id/guests/import"
        element={<GuestImportRoute session={session} />}
      />
      <Route
        path="/gatherings/:id/guests/:gid/edit"
        element={<GuestEditRoute session={session} />}
      />
      <Route path="/gatherings/:id/groups" element={<GroupsRoute session={session} />} />
      <Route path="/gatherings/:id/groups/new" element={<GroupNewRoute session={session} />} />
      <Route
        path="/gatherings/:id/groups/:groupId/edit"
        element={<GroupEditRoute session={session} />}
      />
      <Route
        path="/gatherings/:id/groups/:groupId/members"
        element={<GroupMembersRoute session={session} />}
      />
      <Route path="/gatherings/:id/seating" element={<SeatingRoute session={session} />} />
      <Route path="/gatherings/:id/gifts" element={<GiftsRoute session={session} />} />
      <Route path="/gatherings/:id/gifts/new" element={<GiftNewRoute session={session} />} />
      <Route
        path="/gatherings/:id/gifts/:giftId/edit"
        element={<GiftEditRoute session={session} />}
      />
      <Route path="/gatherings/:id/prizes" element={<PrizesRoute session={session} />} />
      <Route path="/gatherings/:id/prizes/new" element={<PrizeNewRoute session={session} />} />
      <Route
        path="/gatherings/:id/prizes/import"
        element={<PrizeImportRoute session={session} />}
      />
      <Route
        path="/gatherings/:id/prizes/:prizeId/edit"
        element={<PrizeEditRoute session={session} />}
      />
      <Route path="/gatherings/:id/testdata" element={<TestDataRoute session={session} />} />
      <Route path="*" element={<NotFound />} />
    </Routes>
  )
}

export default App
