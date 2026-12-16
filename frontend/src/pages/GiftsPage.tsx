// 禮物登記（/gatherings/{id}/gifts）：禮金簿列表、禮金合計與刪除，
// 依登記順序排列。資料來自 /api/gatherings/{id}/gifts。
import { useCallback, useEffect, useState } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GiftsData, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from 'react-router'
import {
  alertClass,
  btnDangerCompact,
  btnInline,
  cardClass,
  listHeadClass,
  subClass,
} from '../ui'

function formatAmount(amount: number): string {
  return amount.toLocaleString('en-US')
}

export function GiftsPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const [data, setData] = useState<GiftsData | null>(null)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    let cancelled = false
    api
      .gifts(gatheringId)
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
    document.title = '禮物登記 · Gatherings'
    return load()
  }, [load])

  useEffect(() => {
    if (data) {
      document.title = `禮物登記 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  const remove = (giftId: string, name: string) => {
    if (busy) {
      return
    }
    if (!window.confirm(`確定要刪除「${name}」的禮物登記嗎？此操作無法復原。`)) {
      return
    }
    setBusy(true)
    setError('')
    api
      .deleteGift(gatheringId, giftId)
      .then(() => api.gifts(gatheringId))
      .then((next) => setData(next))
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 401) {
          window.location.assign('/landing')
          return
        }
        setError(errorMessage(err))
      })
      .finally(() => setBusy(false))
  }

  return (
    <AppShell
      session={session}
      active="gifts"
      gathering={
        data ? { id: gatheringId, name: data.gathering.name } : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">禮物登記</h1>
            <p className={subClass}>
              {data ? data.gathering.name : '載入中…'}
              {data && data.gifts.length > 0
                ? ` · 共 ${data.gifts.length} 筆 · 禮金合計 ${formatAmount(data.totalAmount)} 元`
                : ''}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Link to={`/gatherings/${gatheringId}/gifts/new`} className={btnInline}>
              + 新增禮物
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

        {data && data.gifts.length > 0 && (
          <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
            {data.gifts.map((gift) => (
              <li key={gift.id} className="flex items-center gap-2 py-3">
                <Link
                  to={`/gatherings/${gatheringId}/gifts/${gift.id}/edit`}
                  className="flex min-w-0 flex-1 items-center rounded-xl px-2 py-1.5 transition-colors hover:bg-neutral-50 dark:hover:bg-neutral-800/60"
                >
                  <span className="min-w-0">
                    <span className="block truncate text-base font-semibold">{gift.name}</span>
                    <span className={subClass}>
                      {gift.amount !== null
                        ? `禮金 ${formatAmount(gift.amount)} 元${gift.description ? ' · ' : ''}`
                        : ''}
                      {gift.description}
                    </span>
                  </span>
                </Link>
                <button
                  type="button"
                  className={btnDangerCompact}
                  disabled={busy}
                  onClick={() => remove(gift.id, gift.name)}
                >
                  刪除
                </button>
              </li>
            ))}
          </ul>
        )}

        {data && data.gifts.length === 0 && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何禮物</p>
            <p className={`${subClass} mb-5`}>
              在收禮台逐筆登記賓客的禮金或實物禮物，這裡就是這場活動的禮金簿。
            </p>
            <Link to={`/gatherings/${gatheringId}/gifts/new`} className={btnInline}>
              登記第一筆禮物
            </Link>
          </div>
        )}
      </div>
    </AppShell>
  )
}
