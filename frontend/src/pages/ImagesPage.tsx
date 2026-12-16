// 活動圖片（/gatherings/{id}/images）：上傳封面、簽到頁背景與大屏背景，
// 依用途分區顯示縮圖與檔名，並可逐張刪除。資料來自 /api/gatherings/{id}/images。
import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { ImagesData, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link } from 'react-router'
import {
  alertClass,
  btnDangerCompact,
  btnGhostCompact,
  btnInline,
  cardClass,
  inputClass,
  labelClass,
  listHeadClass,
  subClass,
} from '../ui'

function formatBytes(bytes: number): string {
  if (bytes < 1024) {
    return `${bytes} B`
  }
  if (bytes < 1024 * 1024) {
    return `${Math.round(bytes / 1024)} KB`
  }
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

const typeOptions = [
  { value: 'cover', label: '封面' },
  { value: 'checkin_background', label: '簽到頁背景' },
  { value: 'draw_background', label: '大屏背景' },
]

export function ImagesPage({
  session,
  gatheringId,
}: {
  session: Session
  gatheringId: string
}) {
  const [data, setData] = useState<ImagesData | null>(null)
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [type, setType] = useState('cover')
  const [busy, setBusy] = useState(false)
  const fileRef = useRef<HTMLInputElement>(null)

  const load = useCallback(() => {
    let cancelled = false
    api
      .images(gatheringId)
      .then((next) => {
        if (!cancelled) {
          setData(next)
          setLoadError('')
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
  }, [gatheringId])

  useEffect(() => {
    document.title = '活動圖片 · Gatherings'
    return load()
  }, [load])

  useEffect(() => {
    if (data) {
      document.title = `活動圖片 · ${data.gathering.name} · Gatherings`
    }
  }, [data])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    const file = fileRef.current?.files?.[0]
    if (!file) {
      setError('請選擇要上傳的圖片。')
      return
    }
    const form = new FormData()
    form.set('type', type)
    form.set('file', file)
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await api.uploadImage(gatheringId, form)
      if (fileRef.current) {
        fileRef.current.value = ''
      }
      const next = await api.images(gatheringId)
      setData(next)
      setNotice('圖片已上傳。')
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

  const remove = async (id: string, label: string) => {
    if (busy) {
      return
    }
    if (!window.confirm(`確定要刪除這張${data?.gathering.name ?? ''}的圖片嗎？此操作無法復原。`)) {
      return
    }
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await api.deleteImage(gatheringId, id)
      const next = await api.images(gatheringId)
      setData(next)
      setNotice(`已刪除${label}。`)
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

  return (
    <AppShell
      session={session}
      active="images"
      gathering={
        data
          ? { id: gatheringId, name: data.gathering.name }
          : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">活動圖片</h1>
            <p className={subClass}>
              {data ? data.gathering.name : '載入中…'}
              {data && data.count > 0 ? ` · 共 ${data.count} 張` : ''}
            </p>
          </div>
          <div className="flex items-center gap-2">
            <Link to={`/gatherings/${gatheringId}/dashboard`} className={btnGhostCompact}>
              現場總覽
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
        {notice && (
          <div className="mb-4 rounded-xl border border-emerald-200 bg-emerald-50 px-4 py-3 text-sm text-emerald-800 dark:border-emerald-500/40 dark:bg-emerald-500/10 dark:text-emerald-300">
            {notice}
          </div>
        )}

        <form className="mb-6 space-y-3" onSubmit={submit}>
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label htmlFor="image-type" className={labelClass}>
                用途
              </label>
              <select
                id="image-type"
                name="type"
                className={inputClass}
                value={type}
                onChange={(event) => setType(event.target.value)}
              >
                {typeOptions.map((option) => (
                  <option key={option.value} value={option.value}>
                    {option.label}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="image-file" className={labelClass}>
                圖片檔
              </label>
              <input
                id="image-file"
                ref={fileRef}
                type="file"
                name="file"
                accept="image/png,image/jpeg,image/webp,image/gif"
                className={inputClass}
                required
              />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <button className={btnInline} type="submit" disabled={busy}>
              上傳圖片
            </button>
            <span className={subClass}>
              PNG、JPEG、WebP 或 GIF，單張上限 10 MB；封面只保留一張，重新上傳會取代舊封面。
            </span>
          </div>
        </form>

        {data?.groups.map((group) => (
          <section key={group.type} className="mb-6 last:mb-0">
            <h2 className="mb-3 text-base font-semibold">
              {group.label}
              {group.images.length > 0 ? ` · ${group.images.length} 張` : ''}
            </h2>
            {group.images.length > 0 ? (
              <ul className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                {group.images.map((image) => (
                  <li
                    key={image.id}
                    className="overflow-hidden rounded-xl border border-neutral-200 dark:border-neutral-800"
                  >
                    <img
                      className="aspect-video w-full bg-neutral-100 object-contain dark:bg-neutral-800"
                      src={image.url}
                      alt={image.name}
                      loading="lazy"
                    />
                    <div className="space-y-2 p-3">
                      <div className="min-w-0">
                        <span className="block truncate text-sm font-medium" title={image.name}>
                          {image.name}
                        </span>
                        <span className={subClass}>{formatBytes(image.size)}</span>
                      </div>
                      <button
                        type="button"
                        className={btnDangerCompact}
                        disabled={busy}
                        onClick={() => remove(image.id, group.label)}
                      >
                        刪除
                      </button>
                    </div>
                  </li>
                ))}
              </ul>
            ) : (
              <p className={subClass}>尚未上傳{group.label}。</p>
            )}
          </section>
        ))}
      </div>
    </AppShell>
  )
}
