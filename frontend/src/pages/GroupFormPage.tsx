// 新增／編輯群組（/gatherings/{id}/groups/new 與 .../groups/{groupID}/edit）：
// 群組名稱必填，同場活動不得重複。資料來自 /api/gatherings/{id}/groups。
import { useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import { ApiError, api, errorMessage } from '../api'
import type { Session } from '../api'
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

export function GroupFormPage({
  session,
  gatheringId,
  groupId,
}: {
  session: Session
  gatheringId: string
  groupId: string | null
}) {
  const navigate = useNavigate()
  const [gatheringName, setGatheringName] = useState('…')
  const [name, setName] = useState('')
  const [loaded, setLoaded] = useState(groupId === null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    document.title = `${groupId ? '編輯群組' : '新增群組'} · Gatherings`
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
    if (groupId) {
      requests.push(
        api
          .getGroup(gatheringId, groupId)
          .then((group) => {
            if (mounted.current) {
              setName(group.name)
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
  }, [gatheringId, groupId])

  useEffect(() => {
    if (gatheringName !== '…') {
      document.title = `${groupId ? '編輯群組' : '新增群組'} · ${gatheringName} · Gatherings`
    }
  }, [gatheringName, groupId])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (busy) {
      return
    }
    const body = new URLSearchParams()
    body.set('name', name)
    setBusy(true)
    setError('')
    try {
      if (groupId) {
        await api.updateGroup(gatheringId, groupId, body.toString())
      } else {
        await api.createGroup(gatheringId, body.toString())
      }
      navigate(`/gatherings/${gatheringId}/groups`)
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
    if (busy || !groupId) {
      return
    }
    if (!window.confirm('確定要刪除這個群組嗎？只會移除群組及其成員關聯，不會刪除賓客。')) {
      return
    }
    setBusy(true)
    setError('')
    try {
      await api.deleteGroup(gatheringId, groupId)
      navigate(`/gatherings/${gatheringId}/groups`)
    } catch (err: unknown) {
      if (err instanceof ApiError && err.status === 401) {
        window.location.assign('/landing')
        return
      }
      setError(errorMessage(err))
      setBusy(false)
    }
  }

  const title = groupId ? '編輯群組' : '新增群組'

  return (
    <AppShell
      session={session}
      active="groups"
      gathering={{ id: gatheringId, name: gatheringName }}
    >
      <div className={`${cardClass} max-w-3xl`}>
        <h1 className="text-2xl font-bold tracking-tight">{title}</h1>
        <p className={subClass}>群組名稱必填，且在同一場活動中不得重複。賓客可同時加入多個群組。</p>

        {error && (
          <div className={`${alertClass} mt-4`} role="alert">
            {error}
          </div>
        )}

        <form className="mt-5 space-y-4" onSubmit={submit}>
          <div>
            <label htmlFor="name" className={labelClass}>
              群組名稱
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
              placeholder="例如：新郎親友、公司同事"
            />
          </div>
          {groupId && (
            <p>
              <Link
                to={`/gatherings/${gatheringId}/groups/${groupId}/members`}
                className={btnGhost}
              >
                管理成員
              </Link>
            </p>
          )}
          <div className="flex flex-wrap items-center gap-3 pt-2">
            {groupId && (
              <button type="button" className={btnDanger} disabled={busy} onClick={remove}>
                刪除群組
              </button>
            )}
            <span className="flex-1" />
            <Link to={`/gatherings/${gatheringId}/groups`} className={btnGhost}>
              取消
            </Link>
            <button className={btnInline} type="submit" disabled={busy || !loaded}>
              {groupId ? '儲存變更' : '新增群組'}
            </button>
          </div>
        </form>
      </div>
    </AppShell>
  )
}
