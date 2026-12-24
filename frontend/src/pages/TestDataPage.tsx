// 測試數據（/gatherings/{id}/testdata）：集中放置所有產生測試資料的工具——
// 隨機賓客、隨機獎項與隨機禮物。名字在瀏覽器端抽好，再逐一呼叫既有的建立
// API（/api/gatherings/{id}/guests、/api/gatherings/{id}/prizes、
// /api/gatherings/{id}/gifts），簽到帳密與獎項順序仍由伺服器產生；
// 這頁本身不存任何資料。
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from 'react-router'
import { btnGhostCompact, cardClass, inputClass, listHeadClass, subClass } from '../ui'

// 隨機賓客：三字中文姓名，不重複抽；名字池抽乾後重新開始。
const surnames = '陳林黃張李王吳劉蔡楊許鄭謝洪邱曾廖賴徐周葉蘇莊江呂何蕭羅高潘簡朱鍾游詹沈傅彭余盧'.split('')
const given = '志建俊雅美子怡家永淑明秀佩冠姿柏郁珮書思語芯'.split('')
const given2 = '豪呈宇蓁玲婷軒宏慧芬霖君瑄綺誠惠翔瑋涵蓉珊傑均'.split('')

// 隨機獎項：獎項名＋名額 1–3，名稱不重複抽；順序留空由伺服器接在最後。
const tiers = '頭獎 貳獎 參獎 肆獎 伍獎 特別獎 幸運獎 加碼獎 安慰獎 普獎'.split(' ')
const items = [
  'iPhone 17', 'iPad Air', 'AirPods Pro', 'Apple Watch', '藍牙喇叭', '行動電源',
  '保溫杯', '咖啡機', '掃地機器人', '行李箱', '智慧手錶', '禮券 500 元',
  '超商禮券 1000 元', '電風扇', '藍牙耳機', '氣炸鍋', '電競滑鼠', '機械鍵盤',
]

// 隨機禮物：以常見禮金金額或實物描述擇一登記，送禮人姓名沿用隨機中文名。
// 金額取尾數吉祥的整數（如 1200、6600），實物描述取宴客場合常見的禮品。
const giftAmounts = [1200, 1600, 2000, 2200, 2600, 3600, 6000, 6600, 10000, 12000, 20000, 36000]
const giftItems = [
  '花瓶一對', '紅酒兩瓶', '茶具組', '家電禮盒', '水果籃', '嬰兒用品組',
  '金飾一件', '書畫一幅', '咖啡機', '寢具組', '健康食品禮盒', '按摩椅',
]

function pick<T>(list: T[]): T {
  return list[Math.floor(Math.random() * list.length)]
}

// namePool 產生不重複的名稱；名字池抽乾（到達 limit）後重新開始，
// 與舊頁面的產生器一致。
function namePool(make: () => string, limit: number) {
  const seen = new Set<string>()
  return () => {
    if (seen.size >= limit) {
      seen.clear()
    }
    let name = ''
    do {
      name = make()
    } while (seen.has(name))
    seen.add(name)
    return name
  }
}

const randomGuestName = namePool(
  () => pick(surnames) + pick(given) + pick(given2),
  surnames.length * given.length * given2.length,
)
const randomPrizeName = namePool(
  () => `${pick(tiers)} ${pick(items)}`,
  tiers.length * items.length,
)

interface GeneratorStatus {
  text: string
  ok: boolean
}

// Generator 是頁面上的一組產生器：數量輸入、確認、逐筆呼叫建立 API，
// 回報目前已新增幾個；失敗時停在第幾個並顯示原因。
function Generator({
  title,
  description,
  unit,
  unitName,
  countUnit,
  defaultValue,
  max,
  create,
}: {
  title: string
  description: string
  unit: string
  unitName: string
  countUnit: string
  defaultValue: number
  max: number
  create: () => Promise<unknown>
}) {
  const [count, setCount] = useState(String(defaultValue))
  const [status, setStatus] = useState<GeneratorStatus | null>(null)
  const [busy, setBusy] = useState(false)
  const busyRef = useRef(false)

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busyRef.current) {
      return
    }
    const total = Math.min(max, Math.max(1, parseInt(count, 10) || 1))
    if (!window.confirm(`確定要新增 ${total} ${unitName}嗎？`)) {
      return
    }
    busyRef.current = true
    setBusy(true)
    for (let i = 0; i < total; i++) {
      setStatus({ text: `生成中… ${i}/${total}`, ok: false })
      try {
        await create()
      } catch (err: unknown) {
        if (err instanceof ApiError && err.status === 401) {
          window.location.assign('/landing')
          return
        }
        busyRef.current = false
        setBusy(false)
        setStatus({
          text: `已新增 ${i} ${unit}，第 ${i + 1} ${unit}失敗（${errorMessage(err)}）`,
          ok: false,
        })
        return
      }
    }
    busyRef.current = false
    setBusy(false)
    setStatus({ text: `已新增 ${total} ${unitName}`, ok: true })
  }

  return (
    <section className="rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
      <h2 className="text-base font-semibold">{title}</h2>
      <p className={subClass}>{description}</p>
      <form className="mt-3 flex flex-wrap items-center gap-2" onSubmit={submit}>
        <label className="text-sm font-medium" htmlFor={`${title}-count`}>
          隨機生成
        </label>
        <input
          id={`${title}-count`}
          name="count"
          type="number"
          className={`${inputClass} w-24`}
          value={count}
          onChange={(event) => setCount(event.target.value)}
          min={1}
          max={max}
          step={1}
          inputMode="numeric"
        />
        <span className="text-sm">{countUnit}</span>
        <button className={btnGhostCompact} type="submit" disabled={busy}>
          生成
        </button>
        {status && (
          <span
            role="status"
            className={
              status.ok
                ? 'text-sm text-emerald-700 dark:text-emerald-300'
                : 'text-sm text-neutral-500 dark:text-neutral-400'
            }
          >
            {status.text}
          </span>
        )}
      </form>
    </section>
  )
}

export function TestDataPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const [gatheringName, setGatheringName] = useState('…')
  const [error, setError] = useState('')

  useEffect(() => {
    let cancelled = false
    document.title = '測試數據 · Gatherings'
    api
      .getGathering(gatheringId)
      .then((g) => {
        if (!cancelled) {
          setGatheringName(g.name)
          document.title = `測試數據 · ${g.name} · Gatherings`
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

  return (
    <AppShell
      session={session}
      active="testdata"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">測試數據</h1>
            <p className={subClass}>{gatheringName} · 活動前快速產生示範用的名單、獎項與禮物</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Link to={`/gatherings/${gatheringId}/guests`} className={btnGhostCompact}>
              賓客管理
            </Link>
            <Link to={`/gatherings/${gatheringId}/prizes`} className={btnGhostCompact}>
              獎品管理
            </Link>
            <Link to={`/gatherings/${gatheringId}/gifts`} className={btnGhostCompact}>
              禮物登記
            </Link>
          </div>
        </div>

        {error && <p className="text-sm text-red-700 dark:text-red-300">{error}</p>}

        <div className="grid gap-4 md:grid-cols-2">
          <Generator
            title="隨機賓客"
            description="隨機產生中文姓名並新增賓客，簽到帳號與密碼由系統產生。"
            unit="位"
            unitName="位隨機賓客"
            countUnit="位賓客"
            defaultValue={10}
            max={100}
            create={() => {
              const body = new URLSearchParams()
              body.set('name', randomGuestName())
              return api.createGuest(gatheringId, body.toString())
            }}
          />
          <Generator
            title="隨機獎項"
            description="隨機產生獎項名稱與名額，新獎項自動接在現有獎項之後。"
            unit="個"
            unitName="個隨機獎項"
            countUnit="個獎項"
            defaultValue={5}
            max={30}
            create={() => {
              const body = new URLSearchParams()
              body.set('name', randomPrizeName())
              body.set('quantity', String(1 + Math.floor(Math.random() * 3)))
              return api.createPrize(gatheringId, body.toString())
            }}
          />
          <Generator
            title="隨機禮物"
            description="隨機產生送禮人與禮金金額或實物描述，新增到禮物登記。"
            unit="筆"
            unitName="筆隨機禮物"
            countUnit="筆禮物"
            defaultValue={10}
            max={100}
            create={() => {
              const body = new URLSearchParams()
              body.set('name', randomGuestName())
              // 七成抽禮金、三成抽實物禮物，貼近禮金簿的實際組成。
              if (Math.random() < 0.7) {
                body.set('amount', String(pick(giftAmounts)))
              } else {
                body.set('description', pick(giftItems))
              }
              return api.createGift(gatheringId, body.toString())
            }}
          />
        </div>
      </div>
    </AppShell>
  )
}
