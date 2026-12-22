// 獎品管理（/gatherings/{id}/prizes）：獎項列表（順序、名額、抽獎狀態、
// 限定群組與中獎名單），可切換狀態、抽出一位、取消中獎（重抽）、重新整理，
// 並連結大屏、抽獎控制、匯入與新增。資料來自 /api/gatherings/{id}/prizes；
// 操作回傳換新後的整份清單，直接換上。
import { useCallback, useEffect, useState } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { PrizesData, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from 'react-router'
import {
  alertClass,
  btnGhostCompact,
  btnInline,
  btnInlineCompact,
  cardClass,
  cx,
  listHeadClass,
  subClass,
} from '../ui'

// 抽獎狀態的徽章配色，對應舊頁面的 status-badge。
const statusBadge: Record<string, string> = {
  pending: 'bg-neutral-100 text-neutral-600 dark:bg-neutral-800 dark:text-neutral-300',
  waiting: 'bg-amber-100 text-amber-800 dark:bg-amber-500/15 dark:text-amber-300',
  drawing: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-500/15 dark:text-indigo-300',
  drawn: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-500/15 dark:text-emerald-300',
}

// 狀態切換鈕的固定順序與標籤，與後端 model.PrizeStatus 對應。
const statuses = [
  { value: 'pending', label: '等待' },
  { value: 'waiting', label: '等待抽獎' },
  { value: 'drawing', label: '正在抽獎' },
  { value: 'drawn', label: '已抽完' },
]

export function PrizesPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const [data, setData] = useState<PrizesData | null>(null)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    let cancelled = false
    api
      .prizes(gatheringId)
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
    document.title = '獎品管理 · Gatherings'
    return load()
  }, [load])

  useEffect(() => {
    if (data) {
      document.title = `獎品管理 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  // 清單操作共用一條路：成功就以回傳的清單換上，失敗顯示訊息；
  // busy 期間鎖住按鈕，避免兩個操作同時換清單。
  const run = async (action: () => Promise<PrizesData>) => {
    if (busy) {
      return
    }
    setBusy(true)
    setError('')
    try {
      setData(await action())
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

  const changeStatus = (prizeId: string, status: string) =>
    run(() => api.setPrizeStatus(gatheringId, prizeId, status))

  const drawOne = (prizeId: string) => run(() => api.drawPrizeWinner(gatheringId, prizeId))

  const cancelWinner = (prizeId: string, winnerId: string, guestName: string) => {
    if (!window.confirm(`確定要取消 ${guestName} 的中獎紀錄嗎？此中獎者會回到抽獎池。`)) {
      return
    }
    void run(() => api.cancelPrizeWinner(gatheringId, prizeId, winnerId))
  }

  return (
    <AppShell
      session={session}
      active="prizes"
      gathering={
        data ? { id: gatheringId, name: data.gathering.name } : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">獎品管理</h1>
            <p className={subClass}>
              {data ? data.gathering.name : '載入中…'}
              {data && data.prizes.length > 0
                ? ` · 共 ${data.prizes.length} 個獎項 · 總名額 ${data.totalQuantity} 名`
                : ''}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {/* 大屏與抽獎控制仍是 Go 頁面，以一般連結整頁開啟。 */}
            <a
              className={btnGhostCompact}
              href={`/gatherings/${gatheringId}/screen`}
              target="_blank"
              rel="noopener"
            >
              大屏
            </a>
            <a className={btnGhostCompact} href={`/gatherings/${gatheringId}/draw`}>
              抽獎控制
            </a>
            <Link to={`/gatherings/${gatheringId}/prizes/import`} className={btnGhostCompact}>
              匯入獎品
            </Link>
            <button type="button" className={btnGhostCompact} disabled={busy} onClick={() => void load()}>
              重新整理
            </button>
            <Link to={`/gatherings/${gatheringId}/prizes/new`} className={btnInline}>
              + 新增獎品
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

        {data && data.prizes.length > 0 && (
          <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
            {data.prizes.map((prize) => (
              <li key={prize.id} className="py-3">
                <div className="flex flex-wrap items-center gap-2">
                  <Link
                    to={`/gatherings/${gatheringId}/prizes/${prize.id}/edit`}
                    className="flex min-w-0 flex-1 items-center rounded-xl px-2 py-1.5 transition-colors hover:bg-neutral-50 dark:hover:bg-neutral-800/60"
                  >
                    <span className="min-w-0">
                      <span className="block truncate text-base font-semibold">{prize.name}</span>
                      <span className={subClass}>
                        {prize.quantity} 名
                        {prize.drawnCount > 0 ? ` · 已抽 ${prize.drawnCount}/${prize.quantity}` : ''}{' '}
                        · 順序 {prize.position} · {prize.drawMethodLabel}抽獎
                        {prize.groupName ? ` · 限 ${prize.groupName}` : ''} ·{' '}
                        <span
                          className={cx(
                            'inline-block rounded-full px-2 py-0.5 text-xs font-semibold',
                            statusBadge[prize.status] ?? statusBadge.pending,
                          )}
                        >
                          {prize.statusLabel}
                        </span>
                      </span>
                    </span>
                  </Link>
                  {/* 抽出一位：只在獎項正在抽獎且名額未滿時提供；刪除只在編輯頁。 */}
                  {prize.status === 'drawing' && prize.drawnCount < prize.quantity && (
                    <button
                      type="button"
                      className={btnInlineCompact}
                      disabled={busy}
                      onClick={() => drawOne(prize.id)}
                    >
                      抽出一位
                    </button>
                  )}
                </div>
                <div
                  className="mt-1 flex flex-wrap items-center gap-1.5 px-2"
                  role="group"
                  aria-label={`切換「${prize.name}」的抽獎狀態`}
                >
                  {statuses.map((status) => (
                    <button
                      key={status.value}
                      type="button"
                      className={btnGhostCompact}
                      disabled={busy || prize.status === status.value}
                      onClick={() => changeStatus(prize.id, status.value)}
                    >
                      {status.label}
                    </button>
                  ))}
                </div>
                {prize.winners.length > 0 && (
                  <div className="mt-2 px-2">
                    <span className={`${subClass} mr-2 font-semibold`}>中獎名單</span>
                    <ol className="mt-1 flex flex-wrap gap-2">
                      {prize.winners.map((winner) => (
                        <li
                          key={winner.id}
                          className="flex items-center gap-1.5 rounded-full bg-neutral-100 py-1 pl-3 pr-1.5 text-sm dark:bg-neutral-800"
                        >
                          <span>
                            <span className="font-medium">{winner.guestName}</span>
                            {winner.guestAccount && (
                              <span className="ml-1 text-xs text-neutral-500 dark:text-neutral-400">
                                {winner.guestAccount}
                              </span>
                            )}
                          </span>
                          <button
                            type="button"
                            className="rounded-full px-1.5 text-xs text-neutral-500 transition-colors hover:bg-red-100 hover:text-red-700 disabled:opacity-45 dark:text-neutral-400 dark:hover:bg-red-500/15 dark:hover:text-red-300"
                            disabled={busy}
                            aria-label={`取消 ${winner.guestName} 的中獎紀錄`}
                            title={`取消 ${winner.guestName} 的中獎紀錄（重抽）`}
                            onClick={() => cancelWinner(prize.id, winner.id, winner.guestName)}
                          >
                            ✕
                          </button>
                        </li>
                      ))}
                    </ol>
                  </div>
                )}
              </li>
            ))}
          </ul>
        )}

        {data && data.prizes.length === 0 && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何獎品</p>
            <p className={`${subClass} mb-5`}>
              新增獎項（例如頭獎、三獎）並設定名額，之後就能開放抽獎。
            </p>
            <Link to={`/gatherings/${gatheringId}/prizes/new`} className={btnInline}>
              新增第一個獎項
            </Link>
          </div>
        )}
      </div>
    </AppShell>
  )
}
