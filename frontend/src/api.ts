// 與 Go 後端 JSON API 的型別與呼叫封裝。所有請求都帶同源 cookie，
// 錯誤時以 ApiError 拋出（訊息取自伺服器的 {"error": "..."}）。
export interface Session {
  signedIn: boolean
  label: string
}

export interface GatheringSummary {
  id: string
  name: string
  description: string
  timeZone: string
  schedule: string
}

export interface GatheringDetail {
  id: string
  name: string
  description: string
  startsAt: string
  endsAt: string
  timeZone: string
  textColor: string
  fireworksScale: string
  fireworksSparks: string
  fireworksSparkScale: string
  screenQRCode: boolean
  checkinAccountLabel: string
  checkinPasswordLabel: string
}

export interface CheckinEntry {
  name: string
  time: string
}

export interface DashboardData {
  gathering: {
    id: string
    name: string
    status: string
    statusLabel: string
    timeZone: string
  }
  updatedAt: string
  guestTotal: number
  checkedIn: number
  notCheckedIn: number
  checkinPercent: number
  personTotal: number
  seated: number
  unseated: number
  tableCount: number
  totalSeats: number
  overfullTables: number
  giftCount: number
  cashGiftCount: number
  giftTotal: number
  prizeCount: number
  prizeQuantity: number
  winnerCount: number
  recentCheckins: CheckinEntry[]
}

export class ApiError extends Error {
  status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (init?.headers) {
    Object.assign(headers, init.headers)
  }
  const response = await fetch(path, {
    ...init,
    credentials: 'same-origin',
    headers,
  })
  if (!response.ok) {
    let message = `HTTP ${response.status}`
    try {
      const data: unknown = await response.json()
      if (
        data &&
        typeof data === 'object' &&
        'error' in data &&
        typeof data.error === 'string' &&
        data.error !== ''
      ) {
        message = data.error
      }
    } catch {
      // 回應不是 JSON（例如反向代理的錯誤頁），沿用 HTTP 狀態碼當訊息。
    }
    throw new ApiError(response.status, message)
  }
  if (response.status === 204) {
    return undefined as T
  }
  return (await response.json()) as T
}

// formHeaders 是表單欄位送往 Go handler 的 content type：欄位名稱與
// 既有的 HTML 表單一致，後端沿用同一套解析與驗證。
const formHeaders = { 'Content-Type': 'application/x-www-form-urlencoded' }

export function errorMessage(err: unknown): string {
  if (err instanceof Error && err.message) {
    return err.message
  }
  return '操作失敗，請再試一次。'
}

export const api = {
  session: () => request<Session>('/api/session'),
  listGatherings: () => request<{ gatherings: GatheringSummary[] }>('/api/gatherings'),
  getGathering: (id: string) => request<GatheringDetail>(`/api/gatherings/${id}`),
  createGathering: (body: string) =>
    request<GatheringDetail>('/api/gatherings', {
      method: 'POST',
      headers: formHeaders,
      body,
    }),
  updateGathering: (id: string, body: string) =>
    request<GatheringDetail>(`/api/gatherings/${id}`, {
      method: 'PUT',
      headers: formHeaders,
      body,
    }),
  deleteGathering: (id: string) =>
    request<void>(`/api/gatherings/${id}`, { method: 'DELETE' }),
  dashboard: (id: string) => request<DashboardData>(`/api/gatherings/${id}/dashboard`),
  setStatus: (id: string, status: string) =>
    request<{ status: string }>(`/api/gatherings/${id}/status`, {
      method: 'POST',
      headers: formHeaders,
      body: new URLSearchParams({ status }).toString(),
    }),
}
