// 新增／編輯禮物（/gatherings/{id}/gifts/new 與 .../gifts/{giftID}/edit）：
// 送禮人姓名必填，禮金金額與禮物描述至少填一項；編輯時清空欄位表示改成
// 另一種禮物。資料來自 /api/gatherings/{id}/gifts。
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GuestItem, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link, useNavigate } from 'react-router'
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

export function GiftFormPage({
  session,
  gatheringId,
  giftId,
}: {
  session: Session
  gatheringId: string
  giftId: string | null
}) {
  const navigate = useNavigate()
  const [gatheringName, setGatheringName] = useState('…')
  const [guests, setGuests] = useState<GuestItem[]>([])
  const [name, setName] = useState('')
  const [guestId, setGuestId] = useState('')
  const [amount, setAmount] = useState('')
  const [description, setDescription] = useState('')
  const [loaded, setLoaded] = useState(giftId === null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    document.title = `${giftId ? '編輯禮物' : '新增禮物'} · Gatherings`
    const handleError = (err: unknown) => {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      if (mounted.current) {
        setError(errorMessage(err))
      }
    }
    const requests: Array<Promise<void>> = [
      api
        .getGathering(gatheringId)
        .then((g) => {
          if (mounted.current) {
            setGatheringName(g.name)
          }
        })
        .catch(handleError),
      api
        .guests(gatheringId, '', '')
        .then((data) => {
          if (mounted.current) {
            setGuests(data.guests)
          }
        })
        .catch(handleError),
    ]
    if (giftId) {
      requests.push(
        api
          .getGift(gatheringId, giftId)
          .then((gift) => {
            if (mounted.current) {
              setName(gift.name)
              setGuestId(gift.guestId)
              setAmount(gift.amount === null ? '' : String(gift.amount))
              setDescription(gift.description)
              setLoaded(true)
            }
          })
          .catch(handleError),
      )
    }
    Promise.all(requests).catch(() => undefined)
    return () => {
      mounted.current = false
    }
  }, [gatheringId, giftId])

  useEffect(() => {
    if (gatheringName !== '…') {
      document.title = `${giftId ? '編輯禮物' : '新增禮物'} · ${gatheringName} · Gatherings`
    }
  }, [gatheringName, giftId])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    const body = new URLSearchParams()
    body.set('name', name)
    body.set('guest_id', guestId)
    body.set('amount', amount)
    body.set('description', description)
    setBusy(true)
    setError('')
    try {
      if (giftId) {
        await api.updateGift(gatheringId, giftId, body.toString())
      } else {
        await api.createGift(gatheringId, body.toString())
      }
      navigate(`/gatherings/${gatheringId}/gifts`)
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
    if (busy || !giftId) {
      return
    }
    if (!window.confirm('確定要刪除這筆禮物登記嗎？此操作無法復原。')) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.deleteGift(gatheringId, giftId)
      navigate(`/gatherings/${gatheringId}/gifts`)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const title = giftId ? '編輯禮物' : '新增禮物'

  return (
    <AppShell
      session={session}
      active="gifts"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
        <p className={subClass}>
          送禮人姓名必填；禮金金額與禮物描述至少填一項——純包禮金就留空描述，純送禮物就留空金額。編輯時清空欄位表示改成另一種禮物。
        </p>

        {error && (
          <div className={`${alertClass} mt-4`} role="alert">
            {error}
          </div>
        )}

        <form className="mt-5 space-y-4" onSubmit={submit}>
          <div>
            <label htmlFor="name" className={labelClass}>
              送禮人姓名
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
            <label htmlFor="guest_id" className={labelClass}>
              連結賓客（可選）
            </label>
            <select
              id="guest_id"
              name="guest_id"
              className={inputClass}
              value={guestId}
              onChange={(event) => setGuestId(event.target.value)}
            >
              <option value="">不連結賓客</option>
              {guests.map((guest) => (
                <option key={guest.id} value={guest.id}>
                  {guest.name}
                </option>
              ))}
            </select>
          </div>
          <div className="grid gap-4 md:grid-cols-2">
            <div>
              <label htmlFor="amount" className={labelClass}>
                禮金金額（可留空）
              </label>
              <input
                id="amount"
                name="amount"
                type="number"
                className={inputClass}
                value={amount}
                onChange={(event) => setAmount(event.target.value)}
                min={1}
                step={1}
                inputMode="numeric"
                placeholder="例如：6000"
              />
            </div>
            <div>
              <label htmlFor="description" className={labelClass}>
                禮物描述（可留空）
              </label>
              <input
                id="description"
                name="description"
                type="text"
                className={inputClass}
                value={description}
                onChange={(event) => setDescription(event.target.value)}
                maxLength={1024}
                placeholder="例如：花瓶一對"
              />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-2">
            {giftId && (
              <button type="button" className={btnDanger} disabled={busy} onClick={remove}>
                刪除禮物
              </button>
            )}
            <span className="flex-1" />
            <Link to={`/gatherings/${gatheringId}/gifts`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy || !loaded}>
              {giftId ? '儲存變更' : '新增禮物'}
            </button>
          </div>
        </form>
      </div>
    </AppShell>
  )
}
