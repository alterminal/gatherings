// 匯入賓客（/gatherings/{id}/guests/import）：上傳 Excel（.xlsx）名單一次
// 建立多位賓客；任一列有誤整批不匯入並列出列號與原因。範本下載仍是 Go
// 後端的一般檔案回應，送出改打 POST /api/gatherings/{id}/guests/import。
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

export function GuestImportPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const { navigate } = useRouter()
  const [gatheringName, setGatheringName] = useState('…')
  const [file, setFile] = useState<File | null>(null)
  const [error, setError] = useState('')
  const [rowErrors, setRowErrors] = useState<string[]>([])
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    let cancelled = false
    document.title = '匯入賓客 · Gatherings'
    api
      .getGathering(gatheringId)
      .then((g) => {
        if (!cancelled) {
          setGatheringName(g.name)
          document.title = `匯入賓客 · ${g.name} · Gatherings`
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
      await api.importGuests(gatheringId, form)
      navigate(`/gatherings/${gatheringId}/guests`)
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
      active="guests"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">匯入賓客</h1>
        <p className={subClass}>
          上傳 Excel（.xlsx）名單一次建立多位賓客。姓名必填；帳號與密碼可留空，留空自動產生 6 碼；桌次可留空，填寫時須與此活動既有的桌次名稱相同，匯入後直接入座；群組可留空，多個群組使用半形逗號（,）分隔，例如「親友,同事」，不存在的群組會自動建立；人數可留空，預設為 1，填寫時須為正整數，僅用於座位安排；單次最多 1000 位。任一列有誤時整批不匯入，並列出列號與原因。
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
            <Link href={`/gatherings/${gatheringId}/guests`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy}>
              匯入賓客
            </button>
          </div>
        </form>

        <div className="mt-4 flex flex-wrap items-center gap-3">
          <a
            className={btnGhost}
            href={`/gatherings/${gatheringId}/guests/import/template`}
          >
            下載範本
          </a>
          <span className={subClass}>
            第一列為欄位名稱（姓名、帳號、密碼、桌次、群組、人數；舊五欄範本仍可使用），賓客資料自第二列起。
          </span>
        </div>
      </div>
    </AppShell>
  )
}
