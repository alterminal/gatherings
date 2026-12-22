// 新增／編輯獎品（/gatherings/{id}/prizes/new 與 .../prizes/{prizeId}/edit）：
// 名稱與名額必填，順序留空接在最後（編輯時留空維持原順序），抽獎方法為
// 普通或群組，限定群組可選（留空為所有人）。資料來自 /api/gatherings/{id}/prizes
// 與 /api/gatherings/{id}/groups。
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GuestGroupItem, Session } from '../api'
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

// 抽獎方法的選項，與後端 prizeDrawMethods 的順序一致。
const drawMethods = [
  { value: 'normal', label: '普通' },
  { value: 'group', label: '群組' },
]

export function PrizeFormPage({
  session,
  gatheringId,
  prizeId,
}: {
  session: Session
  gatheringId: string
  prizeId: string | null
}) {
  const navigate = useNavigate()
  const [gatheringName, setGatheringName] = useState('…')
  const [groups, setGroups] = useState<GuestGroupItem[]>([])
  const [name, setName] = useState('')
  const [quantity, setQuantity] = useState('')
  const [position, setPosition] = useState('')
  const [drawMethod, setDrawMethod] = useState('normal')
  const [groupId, setGroupId] = useState('')
  const [loaded, setLoaded] = useState(prizeId === null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    document.title = `${prizeId ? '編輯獎品' : '新增獎品'} · Gatherings`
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
        .groups(gatheringId)
        .then((data) => {
          if (mounted.current) {
            setGroups(data.groups)
          }
        })
        .catch(handleError),
    ]
    if (prizeId) {
      requests.push(
        api
          .getPrize(gatheringId, prizeId)
          .then((prize) => {
            if (mounted.current) {
              setName(prize.name)
              setQuantity(String(prize.quantity))
              setPosition(String(prize.position))
              setDrawMethod(prize.drawMethod || 'normal')
              setGroupId(prize.groupId)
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
  }, [gatheringId, prizeId])

  useEffect(() => {
    if (gatheringName !== '…') {
      document.title = `${prizeId ? '編輯獎品' : '新增獎品'} · ${gatheringName} · Gatherings`
    }
  }, [gatheringName, prizeId])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    const body = new URLSearchParams()
    body.set('name', name)
    body.set('quantity', quantity)
    body.set('position', position)
    body.set('draw_method', drawMethod)
    body.set('group_id', groupId)
    setBusy(true)
    setError('')
    try {
      if (prizeId) {
        await api.updatePrize(gatheringId, prizeId, body.toString())
      } else {
        await api.createPrize(gatheringId, body.toString())
      }
      navigate(`/gatherings/${gatheringId}/prizes`)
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
    if (busy || !prizeId) {
      return
    }
    if (!window.confirm('確定要刪除這個獎項嗎？它的中獎紀錄會一併刪除，此操作無法復原。')) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.deletePrize(gatheringId, prizeId)
      navigate(`/gatherings/${gatheringId}/prizes`)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const title = prizeId ? '編輯獎品' : '新增獎品'

  return (
    <AppShell
      session={session}
      active="prizes"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
        <p className={subClass}>
          獎項名稱與名額必填；順序決定抽獎與列表的排列，留空自動接在最後。群組抽獎的獎項由抽獎控制頁逐輪選擇群組；限定群組則固定只從該群組抽出。
        </p>

        {error && (
          <div className={`${alertClass} mt-4`} role="alert">
            {error}
          </div>
        )}

        <form className="mt-5 space-y-4" onSubmit={submit}>
          <div>
            <label htmlFor="name" className={labelClass}>
              獎品名稱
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
              placeholder="例如：頭獎：iPhone 17"
            />
          </div>
          <div className="grid gap-4 md:grid-cols-2">
            <div>
              <label htmlFor="quantity" className={labelClass}>
                名額
              </label>
              <input
                id="quantity"
                name="quantity"
                type="number"
                className={inputClass}
                value={quantity}
                onChange={(event) => setQuantity(event.target.value)}
                min={1}
                max={9999}
                step={1}
                inputMode="numeric"
                required
                placeholder="例如：1"
              />
            </div>
            <div>
              <label htmlFor="position" className={labelClass}>
                順序（可留空）
              </label>
              <input
                id="position"
                name="position"
                type="number"
                className={inputClass}
                value={position}
                onChange={(event) => setPosition(event.target.value)}
                min={0}
                step={1}
                inputMode="numeric"
                placeholder="留空接在最後"
              />
            </div>
          </div>
          <div className="grid gap-4 md:grid-cols-2">
            <div>
              <label htmlFor="draw_method" className={labelClass}>
                抽獎方法
              </label>
              <select
                id="draw_method"
                name="draw_method"
                className={inputClass}
                value={drawMethod}
                onChange={(event) => setDrawMethod(event.target.value)}
              >
                {drawMethods.map((method) => (
                  <option key={method.value} value={method.value}>
                    {method.label}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="group_id" className={labelClass}>
                限定群組（可選）
              </label>
              <select
                id="group_id"
                name="group_id"
                className={inputClass}
                value={groupId}
                onChange={(event) => setGroupId(event.target.value)}
              >
                <option value="">所有人</option>
                {groups.map((group) => (
                  <option key={group.id} value={group.id}>
                    {group.name}
                  </option>
                ))}
              </select>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-2">
            {prizeId && (
              <button type="button" className={btnDanger} disabled={busy} onClick={remove}>
                刪除獎品
              </button>
            )}
            <span className="flex-1" />
            <Link to={`/gatherings/${gatheringId}/prizes`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy || !loaded}>
              {prizeId ? '儲存變更' : '新增獎品'}
            </button>
          </div>
        </form>
      </div>
    </AppShell>
  )
}
