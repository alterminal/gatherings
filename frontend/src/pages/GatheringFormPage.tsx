// 活動設定（/gatherings/new 與 /gatherings/{id}/edit）：建立與編輯共用同一張
// 表單，欄位名稱與原本的 Go 樣板一致；編輯存檔後留在本頁並顯示「已儲存。」。
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GatheringDetail, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link, useNavigate } from 'react-router'
import {
  alertClass,
  alertOkClass,
  btnDanger,
  btnGhost,
  btnInline,
  cardClass,
  hintClass,
  inputClass,
  labelClass,
  listHeadClass,
  subClass,
} from '../ui'

interface FormValues {
  name: string
  description: string
  startsAt: string
  endsAt: string
  timeZone: string
  textColor: string
  useTextColor: boolean
  screenQRCode: boolean
  fireworksScale: string
  fireworksSparks: string
  fireworksSparkScale: string
  checkinAccountLabel: string
  checkinPasswordLabel: string
}

const blankValues: FormValues = {
  name: '',
  description: '',
  startsAt: '',
  endsAt: '',
  timeZone: '',
  textColor: '',
  useTextColor: false,
  screenQRCode: false,
  fireworksScale: '',
  fireworksSparks: '',
  fireworksSparkScale: '',
  checkinAccountLabel: '',
  checkinPasswordLabel: '',
}

function fromDetail(detail: GatheringDetail): FormValues {
  return {
    name: detail.name,
    description: detail.description,
    startsAt: detail.startsAt,
    endsAt: detail.endsAt,
    timeZone: detail.timeZone,
    textColor: detail.textColor,
    useTextColor: detail.textColor !== '',
    screenQRCode: detail.screenQRCode,
    fireworksScale: detail.fireworksScale,
    fireworksSparks: detail.fireworksSparks,
    fireworksSparkScale: detail.fireworksSparkScale,
    checkinAccountLabel: detail.checkinAccountLabel,
    checkinPasswordLabel: detail.checkinPasswordLabel,
  }
}

// toBody 轉成與 HTML 表單相同的欄位：未勾選的核取方塊不送值，
// 未勾選「使用自訂顏色」時也不送 text_color（伺服器視為清空）。
function toBody(values: FormValues): string {
  const body = new URLSearchParams()
  body.set('name', values.name)
  body.set('description', values.description)
  body.set('starts_at', values.startsAt)
  body.set('ends_at', values.endsAt)
  body.set('time_zone', values.timeZone)
  body.set('checkin_account_label', values.checkinAccountLabel)
  body.set('checkin_password_label', values.checkinPasswordLabel)
  if (values.useTextColor) {
    body.set('use_text_color', '1')
    body.set('text_color', values.textColor || '#4f46e5')
  }
  if (values.screenQRCode) {
    body.set('screen_qr_code', '1')
  }
  body.set('fireworks_scale', values.fireworksScale)
  body.set('fireworks_sparks', values.fireworksSparks)
  body.set('fireworks_spark_scale', values.fireworksSparkScale)
  return body.toString()
}

const timeZones = [
  'Asia/Taipei',
  'Asia/Tokyo',
  'Asia/Shanghai',
  'Asia/Hong_Kong',
  'Asia/Singapore',
  'Asia/Bangkok',
  'Asia/Dubai',
  'Europe/London',
  'Europe/Paris',
  'America/New_York',
  'America/Chicago',
  'America/Los_Angeles',
  'Australia/Sydney',
  'UTC',
]

export function GatheringFormPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string | null
}) {
  const navigate = useNavigate()
  const isEdit = gatheringId !== null
  const [values, setValues] = useState<FormValues>(blankValues)
  const [loading, setLoading] = useState(isEdit)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    document.title = `${isEdit ? '編輯活動' : '建立活動'} · Gatherings`
  }, [isEdit])

  useEffect(() => {
    if (gatheringId === null) {
      return
    }
    let cancelled = false
    api
      .getGathering(gatheringId)
      .then((detail) => {
        if (!cancelled) {
          setValues(fromDetail(detail))
          setLoading(false)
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
        setLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [gatheringId])

  const setField = <K extends keyof FormValues>(key: K, value: FormValues[K]) => {
    setValues((current) => ({ ...current, [key]: value }))
    setSaved(false)
  }

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (busy || loading) {
      return
    }
    setBusy(true)
    setError('')
    setSaved(false)
    try {
      if (gatheringId === null) {
        await api.createGathering(toBody(values))
        navigate('/gatherings')
      } else {
        const detail = await api.updateGathering(gatheringId, toBody(values))
        setValues(fromDetail(detail))
        setSaved(true)
      }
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

  const handleDelete = async () => {
    if (gatheringId === null || busy) {
      return
    }
    if (!window.confirm('確定要刪除這場活動嗎？此操作無法復原。')) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.deleteGathering(gatheringId)
      navigate('/gatherings')
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const title = isEdit ? '編輯活動' : '建立活動'
  const submitLabel = isEdit ? '儲存變更' : '建立活動'
  // 舊資料可能存了不在清單中的 IANA 時區，保留為選項，避免存檔時被清空。
  const zoneOptions =
    values.timeZone !== '' && !timeZones.includes(values.timeZone)
      ? [...timeZones, values.timeZone]
      : timeZones

  return (
    <AppShell
      session={session}
      active={isEdit ? 'edit' : 'home'}
      gathering={gatheringId ? { id: gatheringId, name: values.name || '…' } : undefined}
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
            <p className={subClass}>活動名稱必填；時間與描述可留空，之後再補。</p>
            {isEdit && (
              <p className={subClass}>
                匯出檔含活動設定、桌次、群組、賓客與禮金，可到「我的活動」匯入成新活動。
              </p>
            )}
          </div>
          {isEdit && gatheringId && (
            <div className="flex items-center gap-2">
              <a className={btnGhost} href={`/gatherings/${gatheringId}/export`}>
                匯出活動資料（JSON）
              </a>
            </div>
          )}
        </div>

        {loading && <p className={subClass}>載入中…</p>}

        {loadError && (
          <div className={alertClass} role="alert">
            {loadError}
            <div className="mt-3">
              <Link to="/gatherings" className={btnGhost}>
                回到我的活動
              </Link>
            </div>
          </div>
        )}

        {!loading && !loadError && (
          <>
            {error && (
              <div className={alertClass} role="alert">
                {error}
              </div>
            )}
            {saved && (
              <div className={alertOkClass} role="status">
                已儲存。
              </div>
            )}
            <form className="space-y-4" onSubmit={handleSubmit}>
              <div>
                <label className={labelClass} htmlFor="name">
                  活動名稱
                </label>
                <input
                  id="name"
                  name="name"
                  type="text"
                  className={inputClass}
                  maxLength={255}
                  required
                  placeholder="例如：王小明與李小美的婚宴"
                  value={values.name}
                  onChange={(event) => setField('name', event.target.value)}
                />
              </div>

              <div className="grid gap-4 sm:grid-cols-2">
                <div>
                  <label className={labelClass} htmlFor="starts_at">
                    開始時間（可選）
                  </label>
                  <input
                    id="starts_at"
                    name="starts_at"
                    type="datetime-local"
                    className={inputClass}
                    value={values.startsAt}
                    onChange={(event) => setField('startsAt', event.target.value)}
                  />
                </div>
                <div>
                  <label className={labelClass} htmlFor="ends_at">
                    結束時間（可選）
                  </label>
                  <input
                    id="ends_at"
                    name="ends_at"
                    type="datetime-local"
                    className={inputClass}
                    value={values.endsAt}
                    onChange={(event) => setField('endsAt', event.target.value)}
                  />
                </div>
              </div>

              <div>
                <label className={labelClass} htmlFor="time_zone">
                  時區（可選）
                </label>
                <select
                  id="time_zone"
                  name="time_zone"
                  className={inputClass}
                  value={values.timeZone}
                  onChange={(event) => setField('timeZone', event.target.value)}
                >
                  <option value="">沿用伺服器時區</option>
                  {zoneOptions.map((zone) => (
                    <option key={zone} value={zone}>
                      {zone}
                    </option>
                  ))}
                </select>
                <p className={`mt-1.5 ${hintClass}`}>
                  上面的開始與結束時間以此時區輸入與顯示；未選擇時沿用伺服器所在時區。
                </p>
              </div>

              <div>
                <label className={labelClass} htmlFor="description">
                  描述（可選）
                </label>
                <textarea
                  id="description"
                  name="description"
                  rows={4}
                  maxLength={1024}
                  className={inputClass}
                  placeholder="給自己看的備註，例如場地、流程⋯"
                  value={values.description}
                  onChange={(event) => setField('description', event.target.value)}
                />
              </div>

              <div>
                <label className={labelClass} htmlFor="checkin_account_label">
                  簽到帳號標籤（可選）
                </label>
                <input
                  id="checkin_account_label"
                  name="checkin_account_label"
                  type="text"
                  className={inputClass}
                  maxLength={255}
                  placeholder="例如：姓名、手機號碼"
                  value={values.checkinAccountLabel}
                  onChange={(event) => setField('checkinAccountLabel', event.target.value)}
                />
                <p className={`mt-1.5 ${hintClass}`}>
                  簽到頁帳號欄位上方的提示文字，用來告訴賓客該輸入什麼；留空顯示「簽到帳號」。
                </p>
              </div>

              <div>
                <label className={labelClass} htmlFor="checkin_password_label">
                  簽到密碼標籤（可選）
                </label>
                <input
                  id="checkin_password_label"
                  name="checkin_password_label"
                  type="text"
                  className={inputClass}
                  maxLength={255}
                  placeholder="例如：生日、手機末四碼"
                  value={values.checkinPasswordLabel}
                  onChange={(event) => setField('checkinPasswordLabel', event.target.value)}
                />
                <p className={`mt-1.5 ${hintClass}`}>
                  簽到頁密碼欄位上方的提示文字，用來告訴賓客該輸入什麼；留空顯示「簽到密碼」。
                </p>
              </div>

              <div>
                <label className={labelClass} htmlFor="text_color">
                  大屏文字顏色（可選）
                </label>
                <div className="flex flex-wrap items-center gap-3">
                  <input
                    id="text_color"
                    name="text_color"
                    type="color"
                    className="h-10 w-16 cursor-pointer rounded-lg border border-neutral-300 bg-white p-1 dark:border-neutral-700 dark:bg-neutral-900"
                    value={values.textColor || '#4f46e5'}
                    onChange={(event) => {
                      setValues((current) => ({
                        ...current,
                        textColor: event.target.value,
                        useTextColor: true,
                      }))
                      setSaved(false)
                    }}
                  />
                  <label className="flex items-center gap-2 text-sm font-medium">
                    <input
                      id="use_text_color"
                      name="use_text_color"
                      type="checkbox"
                      className="size-4 accent-indigo-600 dark:accent-indigo-300"
                      checked={values.useTextColor}
                      onChange={(event) => setField('useTextColor', event.target.checked)}
                    />
                    使用自訂顏色
                  </label>
                </div>
                <p className={`mt-1.5 ${hintClass}`}>
                  勾選後抽獎大屏的標題、獎項與姓名改用此顏色；未勾選則沿用預設配色。
                </p>
              </div>

              <div>
                <label className={labelClass} htmlFor="screen_qr_code">
                  大屏簽到 QR 碼
                </label>
                <label className="flex items-center gap-2 text-sm font-medium">
                  <input
                    id="screen_qr_code"
                    name="screen_qr_code"
                    type="checkbox"
                    className="size-4 accent-indigo-600 dark:accent-indigo-300"
                    checked={values.screenQRCode}
                    onChange={(event) => setField('screenQRCode', event.target.checked)}
                  />
                  在大屏右下角顯示門口簽到 QR
                </label>
                <p className={`mt-1.5 ${hintClass}`}>
                  勾選後抽獎大屏的右下角會顯示全場共用的簽到 QR（與門口海報同一條連結），賓客可對著投影幕掃碼簽到；隨時勾選或取消，開啟中的大屏會在數秒內跟著顯示或隱藏，不必重新載入。
                </p>
              </div>

              <div>
                <label className={labelClass} htmlFor="fireworks_scale">
                  中獎煙花大小（可選）
                </label>
                <input
                  id="fireworks_scale"
                  name="fireworks_scale"
                  type="number"
                  min="0.5"
                  max="2"
                  step="0.1"
                  inputMode="decimal"
                  className={inputClass}
                  placeholder="1"
                  value={values.fireworksScale}
                  onChange={(event) => setField('fireworksScale', event.target.value)}
                />
                <p className={`mt-1.5 ${hintClass}`}>
                  揭曉中獎者時煙花散開的範圍；1 為預設大小，數字越大越盛大，可填 0.5 到 2。
                </p>
              </div>

              <div>
                <label className={labelClass} htmlFor="fireworks_sparks">
                  中獎煙花火花數（可選）
                </label>
                <input
                  id="fireworks_sparks"
                  name="fireworks_sparks"
                  type="number"
                  min="12"
                  max="200"
                  step="1"
                  inputMode="numeric"
                  className={inputClass}
                  placeholder="48"
                  value={values.fireworksSparks}
                  onChange={(event) => setField('fireworksSparks', event.target.value)}
                />
                <p className={`mt-1.5 ${hintClass}`}>
                  每個爆點噴出的火花數量；留空為預設 48，可填 12 到 200，數字越大越濃密。
                </p>
              </div>

              <div>
                <label className={labelClass} htmlFor="fireworks_spark_scale">
                  中獎煙花火花大小（可選）
                </label>
                <input
                  id="fireworks_spark_scale"
                  name="fireworks_spark_scale"
                  type="number"
                  min="0.5"
                  max="3"
                  step="0.1"
                  inputMode="decimal"
                  className={inputClass}
                  placeholder="1"
                  value={values.fireworksSparkScale}
                  onChange={(event) => setField('fireworksSparkScale', event.target.value)}
                />
                <p className={`mt-1.5 ${hintClass}`}>
                  每顆火花畫出來的粗細與光暈；留空為預設 1，可填 0.5 到 3，與上面的煙花大小（整體散開範圍）互不影響。
                </p>
              </div>

              <div className="mt-6 flex flex-wrap items-center gap-3">
                {isEdit && (
                  <button
                    className={btnDanger}
                    type="button"
                    onClick={handleDelete}
                    disabled={busy}
                  >
                    刪除活動
                  </button>
                )}
                <span className="text-xs text-neutral-500" role="status" aria-live="polite">
                  {busy ? '儲存中…' : ''}
                </span>
                <span className="flex-1" />
                <Link to="/gatherings" className={btnGhost}>
                  取消
                </Link>
                <button className={btnInline} type="submit" disabled={busy}>
                  {submitLabel}
                </button>
              </div>
            </form>
          </>
        )}
      </div>
    </AppShell>
  )
}
