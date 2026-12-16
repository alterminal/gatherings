// 群組管理（/gatherings/{id}/groups）：列出群組與成員數，可調整順序、
// 管理成員與刪除。資料來自 /api/gatherings/{id}/groups。
import { useCallback, useEffect, useState } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GroupsData, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from 'react-router'
import {
  alertClass,
  btnDangerCompact,
  btnGhostCompact,
  btnInline,
  cardClass,
  listHeadClass,
  subClass,
} from '../ui'

export function GroupsPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const [data, setData] = useState<GroupsData | null>(null)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    let cancelled = false
    api
      .groups(gatheringId)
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
    document.title = '群組管理 · Gatherings'
    return load()
  }, [load])

  useEffect(() => {
    if (data) {
      document.title = `群組管理 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  const handleApiError = (err: unknown) => {
    if (err instanceof ApiError && err.status === 401) {
      window.location.assign('/landing')
      return
    }
    setError(errorMessage(err))
  }

  const move = (groupId: string, direction: 'up' | 'down') => {
    if (busy) {
      return
    }
    setBusy(true)
    setError('')
    api
      .moveGroup(gatheringId, groupId, direction)
      .then((next) => setData(next))
      .catch(handleApiError)
      .finally(() => setBusy(false))
  }

  const remove = (groupId: string, name: string) => {
    if (busy) {
      return
    }
    if (!window.confirm(`確定要刪除「${name}」嗎？只會移除群組及其成員關聯，不會刪除賓客。`)) {
      return
    }
    setBusy(true)
    setError('')
    api
      .deleteGroup(gatheringId, groupId)
      .then(() => {
        const next = api.groups(gatheringId)
        setData(null)
        return next
      })
      .then((next) => setData(next))
      .catch(handleApiError)
      .finally(() => setBusy(false))
  }

  return (
    <AppShell
      session={session}
      active="groups"
      gathering={
        data ? { id: gatheringId, name: data.gathering.name } : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">群組管理</h1>
            <p className={subClass}>
              {data ? data.gathering.name : '載入中…'}
              {data ? ` · 共 ${data.groups.length} 個群組` : ''}
            </p>
          </div>
          <Link to={`/gatherings/${gatheringId}/groups/new`} className={btnInline}>
            + 新增群組
          </Link>
        </div>
        <p className={`${subClass} mb-6`}>
          依親友、同事等分類賓客；同一位賓客可以加入多個群組。用 ↑ ↓ 調整群組在這裡、抽獎頁與匯出檔中的順序。
        </p>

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

        {data && data.groups.length > 0 && (
          <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
            {data.groups.map((group) => (
              <li key={group.id} className="flex flex-wrap items-center gap-2 py-3">
                <Link
                  to={`/gatherings/${gatheringId}/groups/${group.id}/edit`}
                  className="flex min-w-0 flex-1 items-center rounded-xl px-2 py-1.5 transition-colors hover:bg-neutral-50 dark:hover:bg-neutral-800/60"
                >
                  <span className="min-w-0">
                    <span className="block truncate text-base font-semibold">{group.name}</span>
                    <span className={subClass}>{group.memberCount} 位成員</span>
                  </span>
                </Link>
                <button
                  type="button"
                  className={btnGhostCompact}
                  disabled={busy || !group.canMoveUp}
                  title="上移"
                  aria-label={`「${group.name}」上移`}
                  onClick={() => move(group.id, 'up')}
                >
                  ↑
                </button>
                <button
                  type="button"
                  className={btnGhostCompact}
                  disabled={busy || !group.canMoveDown}
                  title="下移"
                  aria-label={`「${group.name}」下移`}
                  onClick={() => move(group.id, 'down')}
                >
                  ↓
                </button>
                <Link
                  to={`/gatherings/${gatheringId}/groups/${group.id}/members`}
                  className={btnGhostCompact}
                >
                  管理成員
                </Link>
                <button
                  type="button"
                  className={btnDangerCompact}
                  disabled={busy}
                  onClick={() => remove(group.id, group.name)}
                >
                  刪除
                </button>
              </li>
            ))}
          </ul>
        )}

        {data && data.groups.length === 0 && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何群組</p>
            <p className={`${subClass} mb-5`}>建立群組後，即可勾選賓客加入群組。</p>
            <Link to={`/gatherings/${gatheringId}/groups/new`} className={btnInline}>
              新增第一個群組
            </Link>
          </div>
        )}
      </div>
    </AppShell>
  )
}
