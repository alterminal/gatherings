// 桌次管理（/gatherings/{id}/tables）：依順序列出活動桌次、總座位數，
// 可新增、批量新增、編輯與刪除。資料來自 /api/gatherings/{id}/tables。
import { useCallback, useEffect, useState } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { Session, TablesData } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from '../router'
import { useRouter } from '../navigation'
import {
  alertClass,
  btnDangerCompact,
  btnGhostCompact,
  btnInline,
  cardClass,
  listHeadClass,
  subClass,
} from '../ui'

export function TablesPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const { navigate } = useRouter()
  const [data, setData] = useState<TablesData | null>(null)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    let cancelled = false
    api
      .tables(gatheringId)
      .then((next) => {
        if (!cancelled) {
          setData(next)
          setLoadError('')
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
        setLoadError(errorMessage(err))
      })
    return () => {
      cancelled = true
    }
  }, [gatheringId])

  useEffect(() => {
    document.title = '桌次管理 · Gatherings'
    return load()
  }, [load])

  useEffect(() => {
    if (data) {
      document.title = `桌次管理 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  const remove = async (tableId: string, name: string) => {
    if (busy) {
      return
    }
    if (
      !window.confirm(
        `確定要刪除「${name}」嗎？已入座的賓客會回到未入座名單，此操作無法復原。`,
      )
    ) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.deleteTable(gatheringId, tableId)
      const next = await api.tables(gatheringId)
      setData(next)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <AppShell
      session={session}
      active="tables"
      gathering={
        data
          ? { id: gatheringId, name: data.gathering.name }
          : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">桌次管理</h1>
            <p className={subClass}>
              {data ? data.gathering.name : '載入中…'}
              {data && data.tables.length > 0
                ? ` · 共 ${data.tables.length} 桌 · 總座位數 ${data.totalSeats} 座`
                : ''}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Link href={`/gatherings/${gatheringId}/tables/batch`} className={btnGhostCompact}>
              批量新增
            </Link>
            <Link href={`/gatherings/${gatheringId}/tables/new`} className={btnInline}>
              + 新增桌次
            </Link>
          </div>
        </div>

        {loadError && (
          <div className={alertClass} role="alert">
            {loadError}
          </div>
        )}
        {error && (
          <div className={alertClass} role="alert">
            {error}
          </div>
        )}

        {data && data.tables.length > 0 && (
          <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
            {data.tables.map((table) => (
              <li key={table.id} className="flex items-center gap-3 py-3">
                <Link
                  href={`/gatherings/${gatheringId}/tables/${table.id}/edit`}
                  className="flex min-w-0 flex-1 items-center rounded-xl px-2 py-1.5 transition-colors hover:bg-neutral-50 dark:hover:bg-neutral-800/60"
                >
                  <span className="min-w-0">
                    <span className="block truncate text-base font-semibold">{table.name}</span>
                    <span className={subClass}>
                      {table.seats} 座 · 順序 {table.position}
                    </span>
                  </span>
                </Link>
                <button
                  type="button"
                  className={btnDangerCompact}
                  disabled={busy}
                  onClick={() => remove(table.id, table.name)}
                >
                  刪除
                </button>
              </li>
            ))}
          </ul>
        )}

        {data && data.tables.length === 0 && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何桌次</p>
            <p className={`${subClass} mb-5`}>
              新增第一桌（例如主桌），之後就能安排賓客座位與簽到。
            </p>
            <button
              type="button"
              className={btnInline}
              onClick={() => navigate(`/gatherings/${gatheringId}/tables/new`)}
            >
              新增第一桌
            </button>
          </div>
        )}
      </div>
    </AppShell>
  )
}
