// 現場總覽（/gatherings/{id}/dashboard）：主辦方在現場看的統計數字、活動
// 狀態切換與最新簽到名單。資料來自 GET /api/gatherings/{id}/dashboard。
import { useCallback, useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { DashboardData, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from 'react-router'
import {
  alertClass,
  btnGhostCompact,
  cardClass,
  cx,
  listHeadClass,
  subClass,
} from '../ui'

const statuses = [
  { value: 'not_started', label: '未開始' },
  { value: 'started', label: '已開始' },
  { value: 'drawing', label: '抽獎中' },
  { value: 'ended', label: '已結束' },
]

const statusBadge: Record<string, string> = {
  not_started: 'bg-neutral-100 text-neutral-700 dark:bg-neutral-800 dark:text-neutral-300',
  started: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-500/15 dark:text-emerald-300',
  drawing: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-400/15 dark:text-indigo-300',
  ended: 'bg-amber-100 text-amber-800 dark:bg-amber-500/15 dark:text-amber-300',
}

function comma(n: number): string {
  return n.toLocaleString('en-US')
}

function StatCard({
  label,
  value,
  unit,
  children,
}: {
  label: string
  value: string
  unit: string
  children?: ReactNode
}) {
  return (
    <section className="rounded-xl border border-neutral-200 p-5 dark:border-neutral-800">
      <span className="block text-xs font-semibold tracking-wide text-neutral-500 dark:text-neutral-400">
        {label}
      </span>
      <span className="mt-1 block text-3xl font-bold tracking-tight">
        {value}
        <span className="ml-1 text-base font-medium text-neutral-500 dark:text-neutral-400">
          {unit}
        </span>
      </span>
      {children}
    </section>
  )
}

export function DashboardPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const [data, setData] = useState<DashboardData | null>(null)
  const [error, setError] = useState('')
  const [loadError, setLoadError] = useState('')
  const [busy, setBusy] = useState(false)

  const load = useCallback(() => {
    let cancelled = false
    api
      .dashboard(gatheringId)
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
    document.title = '現場總覽 · Gatherings'
    return load()
  }, [load])

  useEffect(() => {
    if (data) {
      document.title = `現場總覽 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  const changeStatus = async (status: string) => {
    if (busy) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.setStatus(gatheringId, status)
      const next = await api.dashboard(gatheringId)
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

  const refresh = () => {
    if (busy) {
      return
    }
    api
      .dashboard(gatheringId)
      .then((next) => {
        setData(next)
        setLoadError('')
      })
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 401) {
          window.location.assign('/landing')
          return
        }
        setError(errorMessage(err))
      })
  }

  return (
    <AppShell
      session={session}
      active="dashboard"
      gathering={
        data
          ? { id: gatheringId, name: data.gathering.name }
          : { id: gatheringId, name: '…' }
      }
    >
      {loadError && !data && (
        <div className={cardClass}>
          <div className={alertClass} role="alert">
            {loadError}
            <div className="mt-3">
              <Link to="/gatherings" className={btnGhostCompact}>
                回到我的活動
              </Link>
            </div>
          </div>
        </div>
      )}

      {!data && !loadError && (
        <div className={cardClass}>
          <p className={subClass}>載入中…</p>
        </div>
      )}

      {data && (
        <div className={cardClass}>
          <div className={listHeadClass}>
            <div>
              <h1 className="text-2xl font-bold tracking-tight">現場總覽</h1>
              <p className={subClass}>
                {data.gathering.name} · 資料時間 {data.updatedAt}
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <a
                className={btnGhostCompact}
                href={`/gatherings/${gatheringId}/qrcodes`}
                target="_blank"
                rel="noopener"
              >
                簽到 QRCode
              </a>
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
              <a className={btnGhostCompact} href={`/gatherings/${gatheringId}/export`}>
                匯出 JSON
              </a>
              <button className={btnGhostCompact} type="button" onClick={refresh} disabled={busy}>
                重新整理
              </button>
            </div>
          </div>

          {error && (
            <div className={alertClass} role="alert">
              {error}
            </div>
          )}

          <section className="mb-6 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-neutral-200 px-4 py-3 dark:border-neutral-800">
            <div className="flex items-center gap-2">
              <span className="text-xs font-semibold tracking-wide text-neutral-500 dark:text-neutral-400">
                活動狀態
              </span>
              <span
                className={cx(
                  'rounded-full px-3 py-1 text-sm font-semibold',
                  statusBadge[data.gathering.status] ?? statusBadge.not_started,
                )}
              >
                {data.gathering.statusLabel}
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {statuses.map((status) => (
                <button
                  key={status.value}
                  type="button"
                  className={btnGhostCompact}
                  disabled={busy || data.gathering.status === status.value}
                  onClick={() => changeStatus(status.value)}
                >
                  {status.label}
                </button>
              ))}
            </div>
          </section>

          <div className="grid gap-4 sm:grid-cols-2">
            <StatCard
              label="簽到進度"
              value={String(data.checkedIn)}
              unit={`/ ${data.guestTotal} 位`}
            >
              <div
                className="mt-3 h-2 w-full overflow-hidden rounded-full bg-neutral-200 dark:bg-neutral-800"
                role="progressbar"
                aria-label="簽到進度"
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={data.checkinPercent}
              >
                <div
                  className="h-full rounded-full bg-indigo-600 dark:bg-indigo-300"
                  style={{ width: `${data.checkinPercent}%` }}
                />
              </div>
              <span className="mt-2 block text-sm text-neutral-500 dark:text-neutral-400">
                已簽到 {data.checkinPercent}% · 未簽到 {data.notCheckedIn} 位
              </span>
            </StatCard>

            <StatCard label="座位安排" value={String(data.seated)} unit={`/ ${data.personTotal} 人`}>
              <span className="mt-2 block text-sm text-neutral-500 dark:text-neutral-400">
                {data.tableCount} 桌 · {data.totalSeats} 個座位 · 未入座 {data.unseated} 人
              </span>
              {data.overfullTables > 0 && (
                <span className="mt-2 block text-sm font-semibold text-red-600 dark:text-red-400">
                  {data.overfullTables} 桌超額
                </span>
              )}
            </StatCard>

            <StatCard label="禮金登記" value={comma(data.giftTotal)} unit="元">
              <span className="mt-2 block text-sm text-neutral-500 dark:text-neutral-400">
                {data.giftCount} 筆登記 · {data.cashGiftCount} 筆禮金
              </span>
            </StatCard>

            <StatCard label="抽獎名額" value={String(data.prizeQuantity)} unit="個">
              <span className="mt-2 block text-sm text-neutral-500 dark:text-neutral-400">
                {data.prizeCount > 0 && `${data.prizeCount} 個獎項 · 已抽出 ${data.winnerCount} 名`}
              </span>
            </StatCard>
          </div>

          <section className="mt-8">
            <h2 className="mb-3 text-base font-semibold">最新簽到</h2>
            {data.recentCheckins.length > 0 ? (
              <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
                {data.recentCheckins.map((entry, index) => (
                  <li key={`${entry.name}-${entry.time}-${index}`} className="flex items-center justify-between gap-3 py-2">
                    <span className="text-sm font-medium">{entry.name}</span>
                    <span className="text-sm text-neutral-500 dark:text-neutral-400">
                      {entry.time}
                    </span>
                  </li>
                ))}
              </ul>
            ) : (
              <p className={subClass}>還沒有人簽到。</p>
            )}
          </section>
        </div>
      )}
    </AppShell>
  )
}
