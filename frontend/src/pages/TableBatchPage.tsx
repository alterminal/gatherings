// 批量新增桌次（/gatherings/{id}/tables/batch）：以名稱範本一次建立多桌，
// 範本中的 {n} 會依序替換為編號，新桌自動接在現有桌次之後。
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from '../router'
import { useRouter } from '../navigation'
import {
  alertClass,
  btnGhost,
  btnInline,
  cardClass,
  inputClass,
  labelClass,
  subClass,
} from '../ui'

export function TableBatchPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const { navigate } = useRouter()
  const [gatheringName, setGatheringName] = useState('…')
  const [template, setTemplate] = useState('第{n}桌')
  const [count, setCount] = useState('')
  const [seats, setSeats] = useState('')
  const [start, setStart] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let cancelled = false
    document.title = '批量新增桌次 · Gatherings'
    api
      .getGathering(gatheringId)
      .then((g) => {
        if (!cancelled) {
          setGatheringName(g.name)
          document.title = `批量新增桌次 · ${g.name} · Gatherings`
        }
      })
      .catch((err: unknown) => {
        if (err instanceof ApiError && err.status === 401) {
          window.location.assign('/landing')
          return
        }
        if (!cancelled) {
          setError(errorMessage(err))
        }
      })
    return () => {
      cancelled = true
    }
  }, [gatheringId])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    const body = new URLSearchParams()
    body.set('template', template)
    body.set('count', count)
    body.set('seats', seats)
    body.set('start', start)
    setBusy(true)
    setError('')
    try {
      await api.batchTables(gatheringId, body.toString())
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

  return (
    <AppShell
      session={session}
      active="tables"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">批量新增桌次</h1>
        <p className={subClass}>
          以名稱範本一次建立多桌，範本中的 {'{n}'} 會依序替換為編號；新桌自動接在現有桌次之後。
        </p>

        {error && (
          <div className={`${alertClass} mt-4`} role="alert">
            {error}
          </div>
        )}

        <form className="mt-5 space-y-4" onSubmit={submit}>
          <div>
            <label htmlFor="template" className={labelClass}>
              名稱範本
            </label>
            <input
              id="template"
              name="template"
              type="text"
              className={inputClass}
              value={template}
              onChange={(event) => setTemplate(event.target.value)}
              maxLength={255}
              required
              placeholder="例如：第{n}桌"
            />
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="count" className={labelClass}>
                桌數
              </label>
              <input
                id="count"
                name="count"
                type="number"
                className={inputClass}
                value={count}
                onChange={(event) => setCount(event.target.value)}
                min={1}
                max={100}
                required
                inputMode="numeric"
                placeholder="例如：12"
              />
            </div>
            <div>
              <label htmlFor="seats" className={labelClass}>
                每桌座位數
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
                placeholder="例如：10"
              />
            </div>
          </div>
          <div>
            <label htmlFor="start" className={labelClass}>
              起始編號（可選）
            </label>
            <input
              id="start"
              name="start"
              type="number"
              className={inputClass}
              value={start}
              onChange={(event) => setStart(event.target.value)}
              min={1}
              inputMode="numeric"
              placeholder="預設 1"
            />
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-2">
            <span className="flex-1" />
            <Link href={`/gatherings/${gatheringId}/tables`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy}>
              批量新增
            </button>
          </div>
        </form>
      </div>
    </AppShell>
  )
}
