// 新增／編輯賓客（/gatherings/{id}/guests/new 與 .../guests/{guestID}/edit）：
// 姓名必填，簽到帳號與密碼留空時新增會自動產生、編輯則保留原本；人數
// 僅用於座位安排，留空為 1。資料來自 /api/gatherings/{id}/guests。
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { Session } from '../api'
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

export function GuestFormPage({
  session,
  gatheringId,
  guestId,
}: {
  session: Session
  gatheringId: string
  guestId: string | null
}) {
  const { navigate } = useRouter()
  const [gatheringName, setGatheringName] = useState('…')
  const [name, setName] = useState('')
  const [personCount, setPersonCount] = useState(guestId ? '' : '1')
  const [account, setAccount] = useState('')
  const [password, setPassword] = useState('')
  const [loaded, setLoaded] = useState(guestId === null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    document.title = `${guestId ? '編輯賓客' : '新增賓客'} · Gatherings`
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
    if (guestId) {
      requests.push(
        api
          .getGuest(gatheringId, guestId)
          .then((guest) => {
            if (mounted.current) {
              setName(guest.name)
              setPersonCount(String(guest.personCount))
              setAccount(guest.account)
              setPassword(guest.password)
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
  }, [gatheringId, guestId])

  useEffect(() => {
    if (gatheringName !== '…') {
      document.title = `${guestId ? '編輯賓客' : '新增賓客'} · ${gatheringName} · Gatherings`
    }
  }, [gatheringName, guestId])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    const body = new URLSearchParams()
    body.set('name', name)
    body.set('person_count', personCount)
    body.set('account', account)
    body.set('password', password)
    setBusy(true)
    setError('')
    try {
      if (guestId) {
        await api.updateGuest(gatheringId, guestId, body.toString())
      } else {
        await api.createGuest(gatheringId, body.toString())
      }
      navigate(`/gatherings/${gatheringId}/guests`)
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
    if (busy || !guestId) {
      return
    }
    if (!window.confirm('確定要刪除這位賓客嗎？此操作無法復原。')) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.deleteGuest(gatheringId, guestId)
      navigate(`/gatherings/${gatheringId}/guests`)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const title = guestId ? '編輯賓客' : '新增賓客'

  return (
    <AppShell
      session={session}
      active="guests"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
        <p className={subClass}>
          姓名必填；簽到帳號與密碼留空時，新增會自動產生，編輯則保留原本。帳號和密碼會顯示在賓客列表上，方便交給賓客。
        </p>

        {error && (
          <div className={`${alertClass} mt-4`} role="alert">
            {error}
          </div>
        )}

        <form className="mt-5 space-y-4" onSubmit={submit}>
          <div>
            <label htmlFor="name" className={labelClass}>
              賓客姓名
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
              placeholder="例如：王小明"
            />
          </div>
          <div>
            <label htmlFor="person_count" className={labelClass}>
              人數（僅用於座位安排）
            </label>
            <input
              id="person_count"
              name="person_count"
              type="number"
              className={inputClass}
              value={personCount}
              onChange={(event) => setPersonCount(event.target.value)}
              min={1}
              step={1}
              inputMode="numeric"
              placeholder="預設為 1"
            />
          </div>
          <div>
            <label htmlFor="account" className={labelClass}>
              簽到帳號（可留空）
            </label>
            <input
              id="account"
              name="account"
              type="text"
              className={inputClass}
              value={account}
              onChange={(event) => setAccount(event.target.value)}
              maxLength={255}
              autoComplete="off"
              spellCheck={false}
              placeholder="留空自動產生"
            />
          </div>
          <div>
            <label htmlFor="password" className={labelClass}>
              簽到密碼（可留空）
            </label>
            <input
              id="password"
              name="password"
              type="text"
              className={inputClass}
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              maxLength={255}
              autoComplete="off"
              spellCheck={false}
              placeholder="留空自動產生"
            />
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-2">
            {guestId && (
              <button type="button" className={btnDanger} disabled={busy} onClick={remove}>
                刪除賓客
              </button>
            )}
            <span className="flex-1" />
            <Link href={`/gatherings/${gatheringId}/guests`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy || !loaded}>
              {guestId ? '儲存變更' : '新增賓客'}
            </button>
          </div>
        </form>
      </div>
    </AppShell>
  )
}
