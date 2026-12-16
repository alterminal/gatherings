// 新增／編輯桌次（/gatherings/{id}/tables/new 與 .../tables/{tid}/edit）：
// 桌次名稱與座位數必填，順序留空時新增會自動排在最後、編輯保留原順序。
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { Session, TableItem } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from '../router'
import { useRouter } from '../navigation'
import {
  alertClass,
  btnDanger,
  btnGhost,
  btnInline,
  cardClass,
  inputClass,
  labelClass,
  subClass,
} from '../ui'

export function TableFormPage({
  session,
  gatheringId,
  tableId,
}: {
  session: Session
  gatheringId: string
  tableId: string | null
}) {
  const { navigate } = useRouter()
  const [gatheringName, setGatheringName] = useState('…')
  const [name, setName] = useState('')
  const [seats, setSeats] = useState('')
  const [position, setPosition] = useState('')
  const [loaded, setLoaded] = useState(tableId === null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    document.title = `${tableId ? '編輯桌次' : '新增桌次'} · Gatherings`
    const requests: Array<Promise<void>> = [
      api
        .getGathering(gatheringId)
        .then((g) => {
          if (mounted.current) {
            setGatheringName(g.name)
          }
        })
        .catch((err: unknown) => {
          if (err instanceof ApiError && err.status === 401) {
            window.location.assign('/landing')
            return
          }
          if (mounted.current) {
            setError(errorMessage(err))
          }
        }),
    ]
    if (tableId) {
      requests.push(
        api
          .getTable(gatheringId, tableId)
          .then((table: TableItem) => {
            if (mounted.current) {
              setName(table.name)
              setSeats(String(table.seats))
              setPosition(String(table.position))
              setLoaded(true)
            }
          })
          .catch((err: unknown) => {
            if (err instanceof ApiError && err.status === 401) {
              window.location.assign('/landing')
              return
            }
            if (mounted.current) {
              setError(errorMessage(err))
            }
          }),
      )
    }
    Promise.all(requests).catch(() => undefined)
    return () => {
      mounted.current = false
    }
  }, [gatheringId, tableId])

  useEffect(() => {
    if (gatheringName !== '…') {
      document.title = `${tableId ? '編輯桌次' : '新增桌次'} · ${gatheringName} · Gatherings`
    }
  }, [gatheringName, tableId])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    const body = new URLSearchParams()
    body.set('name', name)
    body.set('seats', seats)
    body.set('position', position)
    setBusy(true)
    setError('')
    try {
      if (tableId) {
        await api.updateTable(gatheringId, tableId, body.toString())
      } else {
        await api.createTable(gatheringId, body.toString())
      }
      navigate(`/gatherings/${gatheringId}/tables`)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const remove = async () => {
    if (busy || !tableId) {
      return
    }
    if (!window.confirm('確定要刪除這個桌次嗎？此操作無法復原。')) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.deleteTable(gatheringId, tableId)
      navigate(`/gatherings/${gatheringId}/tables`)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const title = tableId ? '編輯桌次' : '新增桌次'

  return (
    <AppShell
      session={session}
      active="tables"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
        <p className={subClass}>
          桌次名稱與座位數必填；順序留空時，新增會自動排在最後，編輯則保留原順序。
        </p>

        {error && (
          <div className={`${alertClass} mt-4`} role="alert">
            {error}
          </div>
        )}

        <form className="mt-5 space-y-4" onSubmit={submit}>
          <div>
            <label htmlFor="name" className={labelClass}>
              桌次名稱
            </label>
            <input
              id="name"
              name="name"
              type="text"
              className={inputClass}
              value={name}
              onChange={(event) => setName(event.target.value)}
              maxLength={255}
              required
              placeholder="例如：主桌"
            />
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="seats" className={labelClass}>
                座位數
              </label>
              <input
                id="seats"
                name="seats"
                type="number"
                className={inputClass}
                value={seats}
                onChange={(event) => setSeats(event.target.value)}
                min={1}
                max={9999}
                required
                inputMode="numeric"
                placeholder="例如：12"
              />
            </div>
            <div>
              <label htmlFor="position" className={labelClass}>
                順序（可選）
              </label>
              <input
                id="position"
                name="position"
                type="number"
                className={inputClass}
                value={position}
                onChange={(event) => setPosition(event.target.value)}
                min={0}
                inputMode="numeric"
                placeholder="自動排在最後"
              />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-2">
            {tableId && (
              <button type="button" className={btnDanger} disabled={busy} onClick={remove}>
                刪除桌次
              </button>
            )}
            <span className="flex-1" />
            <Link href={`/gatherings/${gatheringId}/tables`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy || !loaded}>
              {tableId ? '儲存變更' : '新增桌次'}
            </button>
          </div>
        </form>
      </div>
    </AppShell>
  )
}
