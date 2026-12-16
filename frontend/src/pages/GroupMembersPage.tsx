// 管理群組成員（/gatherings/{id}/groups/{groupID}/members）：勾選要加入
// 群組的賓客，取消勾選後儲存即移出。資料來自 /api/gatherings/{id}/groups/{groupID}/members。
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { GroupMembersData, Session } from '../api'
import { AppShell } from '../components/AppShell'
import { Link, useNavigate } from 'react-router'
import {
  alertClass,
  alertOkClass,
  btnGhost,
  btnGhostCompact,
  btnInline,
  cardClass,
  listHeadClass,
  subClass,
} from '../ui'

export function GroupMembersPage({
  session,
  gatheringId,
  groupId,
}: {
  session: Session
  gatheringId: string
  groupId: string
}) {
  const navigate = useNavigate()
  const [data, setData] = useState<GroupMembersData | null>(null)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [loadError, setLoadError] = useState('')
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const [busy, setBusy] = useState(false)
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    document.title = '管理成員 · Gatherings'
    const load = () => {
      api
        .groupMembers(gatheringId, groupId)
        .then((next) => {
          if (!mounted.current) {
            return
          }
          setData(next)
          setSelected(
            new Set(next.guests.filter((guest) => guest.selected).map((guest) => guest.id)),
          )
          setLoadError('')
        })
        .catch((err: unknown) => {
          if (err instanceof ApiError && err.status === 401) {
            window.location.assign('/landing')
            return
          }
          if (mounted.current) {
            setLoadError(errorMessage(err))
          }
        })
    }
    load()
    return () => {
      mounted.current = false
      setData(null)
    }
  }, [gatheringId, groupId])

  useEffect(() => {
    if (data) {
      document.title = `管理成員 · ${data.group.name} · Gatherings`
    }
  }, [data])

  const toggle = (guestId: string) => {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(guestId)) {
        next.delete(guestId)
      } else {
        next.add(guestId)
      }
      return next
    })
    setSaved(false)
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    setBusy(true)
    setError('')
    setSaved(false)
    try {
      await api.saveGroupMembers(gatheringId, groupId, Array.from(selected))
      const next = await api.groupMembers(gatheringId, groupId)
      setData(next)
      setSelected(
        new Set(next.guests.filter((guest) => guest.selected).map((guest) => guest.id)),
      )
      setSaved(true)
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
      active="groups"
      gathering={
        data ? { id: gatheringId, name: data.gathering.name } : { id: gatheringId, name: '…' }
      }
    >
      <div className={cardClass}>
        <div className={listHeadClass}>
          <div>
            <h1 className="text-2xl font-bold tracking-tight">
              管理成員{data ? ` · ${data.group.name}` : ''}
            </h1>
            <p className={subClass}>
              {data
                ? `${data.gathering.name} · 目前 ${data.memberCount} 位成員 · 共 ${data.guests.length} 位賓客`
                : '載入中…'}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Link
              to={`/gatherings/${gatheringId}/groups/${groupId}/edit`}
              className={btnGhostCompact}
            >
              編輯群組
            </Link>
          </div>
        </div>
        <p className={`${subClass} mb-4`}>
          勾選要加入本群組的賓客；取消勾選後儲存即可移出。全部取消可清空本群組，賓客在其他群組的成員資格不受影響。
        </p>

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
        {saved && (
          <div className={alertOkClass} role="status">
            成員名單已儲存。
          </div>
        )}

        {data && data.guests.length > 0 && (
          <form onSubmit={submit}>
            <fieldset>
              <legend className="mb-2 text-sm font-semibold">選擇群組成員（可複選）</legend>
              <ul className="divide-y divide-neutral-200 dark:divide-neutral-800">
                {data.guests.map((guest) => (
                  <li key={guest.id}>
                    <label
                      htmlFor={`member-${guest.id}`}
                      className="flex cursor-pointer items-center gap-3 rounded-xl px-2 py-2.5 hover:bg-neutral-50 dark:hover:bg-neutral-800/60"
                    >
                      <input
                        id={`member-${guest.id}`}
                        type="checkbox"
                        checked={selected.has(guest.id)}
                        onChange={() => toggle(guest.id)}
                      />
                      <span className="min-w-0">
                        <span className="block truncate text-base font-semibold">
                          {guest.name}
                        </span>
                        <span className={subClass}>帳號 {guest.account}</span>
                      </span>
                    </label>
                  </li>
                ))}
              </ul>
            </fieldset>
            <div className="mt-5 flex flex-wrap items-center gap-3">
              <span className="flex-1" />
              <Link to={`/gatherings/${gatheringId}/groups`} className={btnGhost}>
                返回群組列表
              </Link>
              <button className={btnInline} type="submit" disabled={busy}>
                儲存成員
              </button>
            </div>
          </form>
        )}

        {data && data.guests.length === 0 && (
          <div className="py-8 text-center">
            <p className="text-base font-semibold">還沒有任何賓客</p>
            <p className={`${subClass} mb-5`}>先新增賓客，再回來選擇群組成員。</p>
            <button
              type="button"
              className={btnInline}
              onClick={() => navigate(`/gatherings/${gatheringId}/guests/new`)}
            >
              新增第一位賓客
            </button>
          </div>
        )}

        {data && data.guests.length === 0 && (
          <p className="mt-4">
            <Link to={`/gatherings/${gatheringId}/groups`} className={btnGhost}>
              返回群組列表
            </Link>
          </p>
        )}
      </div>
    </AppShell>
  )
}
