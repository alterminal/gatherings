// 座位安排（/gatherings/{id}/seating）：各桌次與入座賓客、未入座名單，
// 可為每位賓客選桌入座、移桌或改回未入座；超額僅以紅字提示，不擋儲存。
// 資料來自 /api/gatherings/{id}/seating。
import { useCallback, useEffect, useState } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { SeatingData, SeatingGuest, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from 'react-router'
import {
  alertClass,
  btnGhostCompact,
  btnInline,
  btnInlineCompact,
  cardClass,
  cx,
  inputClass,
  listHeadClass,
  subClass,
} from '../ui'

export function SeatingPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const [data, setData] = useState<SeatingData | null>(null)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [choices, setChoices] = useState<Record<string, string>>({})

  const load = useCallback(() => {
    let cancelled = false
    api
      .seating(gatheringId)
      .then((next) => {
        if (!cancelled) {
          setData(next)
          setLoadError('')
          setChoices({})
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
    document.title = '座位安排 · Gatherings'
    return load()
  }, [load])

  useEffect(() => {
    if (data) {
      document.title = `座位安排 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  const handleApiError = (err: unknown) => {
    if (err instanceof ApiError && err.status === 401) {
      window.location.assign('/landing')
      return
    }
    setError(errorMessage(err))
  }

  const seat = (guestId: string, tableId: string) => {
    if (busy) {
      return
    }
    setBusy(true)
    setError('')
    api
      .seatGuest(gatheringId, guestId, tableId)
      .then(() => api.seating(gatheringId))
      .then((next) => {
        setData(next)
        setChoices({})
      })
      .catch(handleApiError)
      .finally(() => setBusy(false))
  }

  const optionList = (current: string, placeholder?: string) => (
    <>
      {placeholder !== undefined && <option value="">{placeholder}</option>}
      {data?.tables.map((table) => (
        <option key={table.id} value={table.id}>
          {table.name}
        </option>
      ))}
      {placeholder === undefined && current === '' && <option value="">未入座</option>}
    </>
  )

  const guestRow = (guest: SeatingGuest, currentTableId: string, seated: boolean) => {
    const value = choices[guest.id] ?? currentTableId
    return (
      <li key={guest.id} className="flex flex-wrap items-center gap-2 py-1.5">
        <span className="min-w-0 flex-1 truncate text-sm">
          {guest.name}（{guest.personCount} 人）
        </span>
        <select
          name="table_id"
          aria-label={seated ? `移動 ${guest.name} 到其他桌次` : `安排 ${guest.name} 入座`}
          className={`${inputClass} w-32 flex-none px-2 py-1 text-xs`}
          value={value}
          onChange={(event) =>
            setChoices((prev) => ({ ...prev, [guest.id]: event.target.value }))
          }
        >
          {seated ? optionList(currentTableId) : optionList(currentTableId, '選擇桌次')}
        </select>
        {seated ? (
          <button
            type="button"
            className={btnGhostCompact}
            disabled={busy}
            onClick={() => seat(guest.id, value)}
          >
            移桌
          </button>
        ) : (
          <button
            type="button"
            className={btnInlineCompact}
            disabled={busy || value === ''}
            onClick={() => seat(guest.id, value)}
          >
            入座
          </button>
        )}
      </li>
    )
  }

  return (
    <AppShell
      session={session}
      active="seating"
      gathering={
        data ? { id: gatheringId, name: data.gathering.name } : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">座位安排</h1>
            <p className={subClass}>
              {data ? data.gathering.name : '載入中…'}
              {data && data.guestTotal > 0
                ? ` · 已入座 ${data.seatedCount} / ${data.guestTotal} 人`
                : ''}
            </p>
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
          <>
            <p className={`${subClass} mb-4`}>
              座位數僅供參考：入座超過座位數時會以紅字提示，不會擋儲存。
            </p>
            <div className="grid gap-4 md:grid-cols-2">
              {data.tables.map((table) => (
                <section
                  key={table.id}
                  className={cx(
                    'rounded-xl border p-4',
                    table.overfull
                      ? 'border-red-300 bg-red-50/50 dark:border-red-500/40 dark:bg-red-500/10'
                      : 'border-neutral-200 dark:border-neutral-800',
                  )}
                >
                  <div className="mb-2 flex items-center justify-between gap-2">
                    <span className="text-base font-semibold">{table.name}</span>
                    <span
                      className={cx(
                        'text-xs',
                        table.overfull
                          ? 'font-semibold text-red-700 dark:text-red-300'
                          : 'text-neutral-500 dark:text-neutral-400',
                      )}
                    >
                      {table.personCount}/{table.seats} 座{table.overfull ? ' · 超額' : ''}
                    </span>
                  </div>
                  {table.guests.length > 0 ? (
                    <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
                      {table.guests.map((guest) => guestRow(guest, table.id, true))}
                    </ul>
                  ) : (
                    <p className={subClass}>尚無賓客入座</p>
                  )}
                </section>
              ))}
            </div>
            {data.seatedCount === 0 && data.unseated.length === 0 && (
              <div className="py-8 text-center">
                <p className="text-base font-semibold">還沒有任何賓客</p>
                <p className={`${subClass} mb-5`}>新增賓客後，即可在此安排座位。</p>
                <Link to={`/gatherings/${gatheringId}/guests/new`} className={btnInline}>
                  新增第一位賓客
                </Link>
              </div>
            )}
          </>
        )}

        {data && data.tables.length === 0 && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何桌次</p>
            <p className={`${subClass} mb-5`}>先建立桌次，才能安排賓客座位。</p>
            <Link to={`/gatherings/${gatheringId}/tables/new`} className={btnInline}>
              新增第一桌
            </Link>
          </div>
        )}

        {data && data.unseated.length > 0 && (
          <div className="mt-8">
            <h2 className="mb-2 text-lg font-bold tracking-tight">
              未入座（{data.unseatedCount}）
            </h2>
            <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
              {data.unseated.map((guest) => guestRow(guest, '', false))}
            </ul>
          </div>
        )}
      </div>
    </AppShell>
  )
}
