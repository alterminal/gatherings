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

export interface GatheringPageInfo {
  id: string
  name: string
}

export interface ImageItem {
  id: string
  name: string
  contentType: string
  size: number
  url: string
}

export interface ImageGroup {
  type: string
  label: string
  images: ImageItem[]
}

export interface ImagesData {
  gathering: GatheringPageInfo
  count: number
  groups: ImageGroup[]
}

export interface TableItem {
  id: string
  name: string
  seats: number
  position: number
}

export interface TablesData {
  gathering: GatheringPageInfo
  tables: TableItem[]
  totalSeats: number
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
  images: (id: string) => request<ImagesData>(`/api/gatherings/${id}/images`),
  uploadImage: (id: string, form: FormData) =>
    request<void>(`/api/gatherings/${id}/images`, { method: 'POST', body: form }),
  deleteImage: (id: string, imageId: string) =>
    request<void>(`/api/gatherings/${id}/images/${imageId}`, { method: 'DELETE' }),
  tables: (id: string) => request<TablesData>(`/api/gatherings/${id}/tables`),
  getTable: (id: string, tableId: string) =>
    request<TableItem>(`/api/gatherings/${id}/tables/${tableId}`),
  createTable: (id: string, body: string) =>
    request<TableItem>(`/api/gatherings/${id}/tables`, {
      method: 'POST',
      headers: formHeaders,
      body,
    }),
  updateTable: (id: string, tableId: string, body: string) =>
    request<TableItem>(`/api/gatherings/${id}/tables/${tableId}`, {
      method: 'PUT',
      headers: formHeaders,
      body,
    }),
  deleteTable: (id: string, tableId: string) =>
    request<void>(`/api/gatherings/${id}/tables/${tableId}`, { method: 'DELETE' }),
  batchTables: (id: string, body: string) =>
    request<{ created: number }>(`/api/gatherings/${id}/tables/batch`, {
      method: 'POST',
      headers: formHeaders,
      body,
    }),
}
