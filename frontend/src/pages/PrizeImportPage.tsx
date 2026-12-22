// 匯入獎品（/gatherings/{id}/prizes/import）：上傳 Excel（.xlsx）一次建立
// 多個獎項；任一列有誤整批不匯入並列出列號與原因。範本下載仍是 Go 後端的
// 一般檔案回應，送出改打 POST /api/gatherings/{id}/prizes/import。
import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link, useNavigate } from 'react-router'
import {
  alertClass,
  btnGhost,
  btnInline,
  cardClass,
  inputClass,
  labelClass,
  subClass,
} from '../ui'

export function PrizeImportPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const navigate = useNavigate()
  const [gatheringName, setGatheringName] = useState('…')
  const [file, setFile] = useState<File | null>(null)
  const [error, setError] = useState('')
  const [rowErrors, setRowErrors] = useState<string[]>([])
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let cancelled = false
    document.title = '匯入獎品 · Gatherings'
    api
      .getGathering(gatheringId)
      .then((g) => {
        if (!cancelled) {
          setGatheringName(g.name)
          document.title = `匯入獎品 · ${g.name} · Gatherings`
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
    if (!file) {
      setError('請選擇要上傳的 Excel 檔案。')
      return
    }
    const form = new FormData()
    form.append('file', file)
    setBusy(true)
    setError('')
    setRowErrors([])
    try {
      await api.importPrizes(gatheringId, form)
      navigate(`/gatherings/${gatheringId}/prizes`)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      if (err instanceof ApiError && err.rowErrors.length > 0) {
        setError(err.message)
        setRowErrors(err.rowErrors)
      } else {
        setError(errorMessage(err))
      }
      setBusy(false)
    }
  }

  return (
    <AppShell
      session={session}
      active="prizes"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">匯入獎品</h1>
        <p className={subClass}>
          上傳 Excel（.xlsx）一次建立多個獎項。第一列為欄位名稱（獎品名稱、名額、順序，另有選填的抽獎方法與限定群組；舊三欄範本仍可使用），資料自第二列起。名額須為 1–9999 的整數；順序留空依序排在現有獎項之後；抽獎方法填「普通」或「群組」，留空為普通；限定群組填此活動既有的群組名稱，留空為所有人。單次最多 1000 個，任一列有誤時整批不匯入，並列出列號與原因。
        </p>

        {error && (
          <div className={`${alertClass} mt-4`} role="alert">
            {error}
            {rowErrors.length > 0 && (
              <ul className="mt-2 list-disc space-y-1 pl-5">
                {rowErrors.map((message, index) => (
                  <li key={index}>{message}</li>
                ))}
              </ul>
            )}
          </div>
        )}

        <form className="mt-5 space-y-4" onSubmit={submit}>
          <div>
            <label htmlFor="file" className={labelClass}>
              Excel 檔案（.xlsx）
            </label>
            <input
              id="file"
              name="file"
              type="file"
              accept=".xlsx"
              required
              className={inputClass}
              onChange={(event) => setFile(event.target.files?.[0] ?? null)}
            />
          </div>
          <div className="flex flex-wrap items-center gap-3 pt-2">
            <span className="flex-1" />
            <Link to={`/gatherings/${gatheringId}/prizes`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy}>
              匯入獎品
            </button>
          </div>
        </form>

        <div className="mt-4 flex flex-wrap items-center gap-3">
          <a
            className={btnGhost}
            href={`/gatherings/${gatheringId}/prizes/import/template`}
          >
            下載範本
          </a>
          <span className={subClass}>範本僅含欄位名稱一列，填寫後直接上傳。</span>
        </div>
      </div>
    </AppShell>
  )
}
