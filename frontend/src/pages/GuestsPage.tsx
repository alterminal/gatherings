// 賓客管理（/gatherings/{id}/guests）：列表（簽到帳號與明文密碼、簽到
// 狀態）、以簽到帳號關鍵字與簽到狀態搜尋、單筆簽到／取消簽到／刪除、
// 批量簽到與重新整理。資料來自 /api/gatherings/{id}/guests。
import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GuestsData, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from '../router'
import { useRouter } from '../navigation'
import {
  alertClass,
  btnDangerCompact,
  btnGhostCompact,
  btnInline,
  btnInlineCompact,
  cardClass,
  inputClass,
  listHeadClass,
  subClass,
} from '../ui'

const codeClass =
  'rounded bg-neutral-100 px-1.5 py-0.5 font-mono text-xs text-neutral-800 dark:bg-neutral-800 dark:text-neutral-200'

// initialFilter 讀出網址的 q 與 status，重新整理或分享連結都保留篩選。
function initialFilter() {
  const params = new URLSearchParams(window.location.search)
  return {
    query: params.get('q') ?? '',
    status: params.get('status') ?? '',
  }
}

export function GuestsPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const { navigate } = useRouter()
  const [data, setData] = useState<GuestsData | null>(null)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [batchError, setBatchError] = useState('')
  const [busy, setBusy] = useState(false)
  const [initial] = useState(initialFilter)
  const [query, setQuery] = useState(initial.query)
  const [status, setStatus] = useState(initial.status)
  const [applied, setApplied] = useState(initial)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const selectAllRef = useRef<HTMLInputElement>(null)

  const load = useCallback(
    (filter: { query: string; status: string }) => {
      let cancelled = false
      api
        .guests(gatheringId, filter.query, filter.status)
        .then((next) => {
          if (!cancelled) {
            setData(next)
            setLoadError('')
            setSelected(new Set())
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
    },
    [gatheringId],
  )

  useEffect(() => {
    document.title = '賓客管理 · Gatherings'
    return load(initial)
  }, [load, initial])

  useEffect(() => {
    if (data) {
      document.title = `賓客管理 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  // 全選框的半選狀態（勾了一部分時顯示橫線）。
  useEffect(() => {
    const selectAll = selectAllRef.current
    if (!selectAll || !data) {
      return
    }
    const total = data.guests.length
    const count = selected.size
    selectAll.checked = total > 0 && count === total
    selectAll.indeterminate = count > 0 && count < total
  }, [selected, data])

  const handleApiError = (err: unknown) => {
    if (err instanceof ApiError && err.status === 401) {
      window.location.assign('/landing')
      return
    }
    setError(errorMessage(err))
  }

  const search = (event: FormEvent) => {
    event.preventDefault()
    const next = { query: query.trim(), status }
    const params = new URLSearchParams()
    if (next.query !== '') {
      params.set('q', next.query)
    }
    if (next.status !== '') {
      params.set('status', next.status)
    }
    const searchString = params.toString()
    const url =
      `/gatherings/${gatheringId}/guests${searchString ? `?${searchString}` : ''}`
    window.history.replaceState(null, '', url)
    setApplied(next)
    setError('')
    load(next)
  }

  const clearFilter = () => {
    setQuery('')
    setStatus('')
    setApplied({ query: '', status: '' })
    window.history.replaceState(null, '', `/gatherings/${gatheringId}/guests`)
    setError('')
    load({ query: '', status: '' })
  }

  const refresh = () => {
    if (busy) {
      return
    }
    setError('')
    setBusy(true)
    api
      .guests(gatheringId, applied.query, applied.status)
      .then((next) => {
        setData(next)
        setSelected(new Set())
        setLoadError('')
      })
      .catch(handleApiError)
      .finally(() => setBusy(false))
  }

  const toggle = (guestId: string) => {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(guestId)) {
        next.delete(guestId)
      } else {
        next.add(guestId)
      }
      return next
    })
  }

  const toggleAll = () => {
    if (!data) {
      return
    }
    if (selected.size === data.guests.length) {
      setSelected(new Set())
    } else {
      setSelected(new Set(data.guests.map((guest) => guest.id)))
    }
  }

  const runAction = async (action: () => Promise<unknown>) => {
    if (busy) {
      return
    }
    setBusy(true)
    setError('')
    setBatchError('')
    try {
      await action()
      const next = await api.guests(gatheringId, applied.query, applied.status)
      setData(next)
      setSelected(new Set())
    } catch (err: unknown) {
      handleApiError(err)
    } finally {
      setBusy(false)
    }
  }

  const batchCheckin = () => {
    if (busy) {
      return
    }
    const ids = Array.from(selected)
    if (ids.length === 0) {
      setBatchError('請先勾選要簽到的賓客。')
      return
    }
    if (!window.confirm(`確定要為勾選的 ${ids.length} 位賓客簽到嗎？`)) {
      return
    }
    void runAction(() => api.batchCheckinGuests(gatheringId, ids))
  }

  const remove = (guestId: string, name: string) => {
    if (busy) {
      return
    }
    if (!window.confirm(`確定要刪除「${name}」嗎？此操作無法復原。`)) {
      return
    }
    void runAction(() => api.deleteGuest(gatheringId, guestId))
  }

  return (
    <AppShell
      session={session}
      active="guests"
      gathering={
        data ? { id: gatheringId, name: data.gathering.name } : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">賓客管理</h1>
            <p className={subClass}>
              {data ? data.gathering.name : '載入中…'}
              {data && data.totalCount > 0
                ? ` · 共 ${data.totalCount} 位賓客 · 已簽到 ${data.checkedInCount}`
                : ''}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <a
              className={btnGhostCompact}
              href={`/gatherings/${gatheringId}/groups`}
            >
              群組管理
            </a>
            <Link
              href={`/gatherings/${gatheringId}/guests/import`}
              className={btnGhostCompact}
            >
              匯入賓客
            </Link>
            <button
              type="button"
              className={btnGhostCompact}
              disabled={busy}
              onClick={refresh}
            >
              重新整理
            </button>
            <Link href={`/gatherings/${gatheringId}/guests/new`} className={btnInline}>
              + 新增賓客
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

        {data && (data.totalCount > 0 || data.filtered) && (
          <form
            className="mb-6 flex flex-wrap items-center gap-2"
            onSubmit={search}
          >
            <label
              htmlFor="guest-search-q"
              className="text-sm font-semibold"
            >
              搜尋賓客
            </label>
            <input
              id="guest-search-q"
              name="q"
              type="search"
              className={`${inputClass} w-56 flex-none`}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="以簽到帳號搜尋"
              autoComplete="off"
              spellCheck={false}
            />
            <select
              name="status"
              aria-label="簽到狀態"
              className={`${inputClass} w-36 flex-none`}
              value={status}
              onChange={(event) => setStatus(event.target.value)}
            >
              <option value="">全部狀態</option>
              <option value="checked-in">已簽到</option>
              <option value="not-checked-in">未簽到</option>
            </select>
            <button type="submit" className={btnGhostCompact}>
              搜尋
            </button>
            {data.filtered && (
              <>
                <button
                  type="button"
                  className={btnGhostCompact}
                  onClick={clearFilter}
                >
                  清除條件
                </button>
                <span
                  className="text-sm text-neutral-500 dark:text-neutral-400"
                  role="status"
                >
                  符合 {data.guests.length} 位
                </span>
              </>
            )}
          </form>
        )}

        {data && data.guests.length > 0 && (
          <>
            <div className="mb-3 flex flex-wrap items-center gap-2">
              <label className="flex items-center gap-1.5 text-sm">
                <input
                  ref={selectAllRef}
                  type="checkbox"
                  onChange={toggleAll}
                />
                全選
              </label>
              <button
                type="button"
                className={btnInlineCompact}
                disabled={busy}
                onClick={batchCheckin}
              >
                勾選者簽到
              </button>
              {batchError && (
                <span className="text-xs text-red-700 dark:text-red-300" role="status">
                  {batchError}
                </span>
              )}
            </div>
            <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
              {data.guests.map((guest) => (
                <li key={guest.id} className="flex items-center gap-3 py-3">
                  <input
                    type="checkbox"
                    checked={selected.has(guest.id)}
                    onChange={() => toggle(guest.id)}
                    aria-label={`選擇 ${guest.name}`}
                  />
                  <Link
                    href={`/gatherings/${gatheringId}/guests/${guest.id}/edit`}
                    className="flex min-w-0 flex-1 items-center rounded-xl px-2 py-1.5 transition-colors hover:bg-neutral-50 dark:hover:bg-neutral-800/60"
                  >
                    <span className="min-w-0">
                      <span className="block truncate text-base font-semibold">
                        {guest.name}
                      </span>
                      <span className={subClass}>
                        座位人數 {guest.personCount} 人 · 帳號{' '}
                        <span className={codeClass}>{guest.account}</span> · 密碼{' '}
                        <span className={codeClass}>{guest.password}</span>
                        {guest.checkedIn ? (
                          <>
                            {' '}
                            ·{' '}
                            <span className="text-emerald-700 dark:text-emerald-300">
                              已簽到 {guest.checkinTime}
                            </span>
                          </>
                        ) : (
                          ' · 未簽到'
                        )}
                      </span>
                    </span>
                  </Link>
                  {guest.checkedIn ? (
                    <button
                      type="button"
                      className={btnGhostCompact}
                      disabled={busy}
                      onClick={() =>
                        void runAction(() => api.uncheckinGuest(gatheringId, guest.id))
                      }
                    >
                      取消簽到
                    </button>
                  ) : (
                    <button
                      type="button"
                      className={btnInlineCompact}
                      disabled={busy}
                      onClick={() =>
                        void runAction(() => api.checkinGuest(gatheringId, guest.id))
                      }
                    >
                      簽到
                    </button>
                  )}
                  <button
                    type="button"
                    className={btnDangerCompact}
                    disabled={busy}
                    onClick={() => remove(guest.id, guest.name)}
                  >
                    刪除
                  </button>
                </li>
              ))}
            </ul>
          </>
        )}

        {data && data.guests.length === 0 && data.filtered && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">沒有符合條件的賓客</p>
            <p className={`${subClass} mb-5`}>
              換個帳號關鍵字或簽到狀態試試，或清除條件看全部名單。
            </p>
            <button type="button" className={btnInline} onClick={clearFilter}>
              清除條件
            </button>
          </div>
        )}

        {data && data.guests.length === 0 && !data.filtered && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何賓客</p>
            <p className={`${subClass} mb-5`}>
              新增賓客即可產生簽到帳號與密碼；賓客報到與抽獎功能將陸續加入。
            </p>
            <button
              type="button"
              className={btnInline}
              onClick={() => navigate(`/gatherings/${gatheringId}/guests/new`)}
            >
              新增第一位賓客
            </button>
          </div>
        )}
      </div>
    </AppShell>
  )
}
