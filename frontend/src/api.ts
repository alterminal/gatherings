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

export interface GuestItem {
  id: string
  name: string
  account: string
  password: string
  personCount: number
  checkinTime: string
  checkedIn: boolean
}

export interface GuestsData {
  gathering: GatheringPageInfo
  guests: GuestItem[]
  totalCount: number
  checkedInCount: number
  query: string
  status: string
  filtered: boolean
}

export interface GuestGroupItem {
  id: string
  name: string
  memberCount: number
  canMoveUp: boolean
  canMoveDown: boolean
}

export interface GroupsData {
  gathering: GatheringPageInfo
  groups: GuestGroupItem[]
}

export interface GroupMemberChoice {
  id: string
  name: string
  account: string
  selected: boolean
}

export interface GroupMembersData {
  gathering: GatheringPageInfo
  group: { id: string; name: string }
  guests: GroupMemberChoice[]
  memberCount: number
}

export interface SeatingGuest {
  id: string
  name: string
  personCount: number
}

export interface SeatedTable {
  id: string
  name: string
  seats: number
  guests: SeatingGuest[]
  personCount: number
  overfull: boolean
}

export interface SeatingData {
  gathering: GatheringPageInfo
  tables: SeatedTable[]
  unseated: SeatingGuest[]
  unseatedCount: number
  seatedCount: number
  guestTotal: number
}

export interface GiftItem {
  id: string
  name: string
  guestId: string
  amount: number | null
  description: string
}

export interface GiftsData {
  gathering: GatheringPageInfo
  gifts: GiftItem[]
  totalAmount: number
}

export interface PrizeWinnerItem {
  id: string
  guestName: string
  guestAccount: string
}

export interface PrizeItem {
  id: string
  name: string
  quantity: number
  position: number
  status: string
  statusLabel: string
  drawMethod: string
  drawMethodLabel: string
  groupId: string
  groupName: string
  drawnCount: number
  winners: PrizeWinnerItem[]
}

export interface PrizesData {
  gathering: GatheringPageInfo
  prizes: PrizeItem[]
  totalQuantity: number
}

export class ApiError extends Error {
  status: number
  rowErrors: string[]

  constructor(status: number, message: string, rowErrors: string[] = []) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.rowErrors = rowErrors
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
    let rowErrors: string[] = []
    try {
      const data: unknown = await response.json()
      if (data && typeof data === 'object') {
        if (
          'error' in data &&
          typeof data.error === 'string' &&
          data.error !== ''
        ) {
          message = data.error
        }
        if ('rowErrors' in data && Array.isArray(data.rowErrors)) {
          rowErrors = data.rowErrors.filter(
            (item): item is string => typeof item === 'string',
          )
        }
      }
    } catch {
      // 回應不是 JSON（例如反向代理的錯誤頁），沿用 HTTP 狀態碼當訊息。
    }
    throw new ApiError(response.status, message, rowErrors)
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
  guests: (id: string, query: string, status: string) => {
    const params = new URLSearchParams()
    if (query !== '') {
      params.set('q', query)
    }
    if (status !== '') {
      params.set('status', status)
    }
    const suffix = params.toString()
    return request<GuestsData>(
      `/api/gatherings/${id}/guests${suffix ? `?${suffix}` : ''}`,
    )
  },
  getGuest: (id: string, guestId: string) =>
    request<GuestItem>(`/api/gatherings/${id}/guests/${guestId}`),
  createGuest: (id: string, body: string) =>
    request<GuestItem>(`/api/gatherings/${id}/guests`, {
      method: 'POST',
      headers: formHeaders,
      body,
    }),
  updateGuest: (id: string, guestId: string, body: string) =>
    request<GuestItem>(`/api/gatherings/${id}/guests/${guestId}`, {
      method: 'PUT',
      headers: formHeaders,
      body,
    }),
  deleteGuest: (id: string, guestId: string) =>
    request<void>(`/api/gatherings/${id}/guests/${guestId}`, {
      method: 'DELETE',
    }),
  checkinGuest: (id: string, guestId: string) =>
    request<GuestItem>(`/api/gatherings/${id}/guests/${guestId}/checkin`, {
      method: 'POST',
    }),
  uncheckinGuest: (id: string, guestId: string) =>
    request<GuestItem>(`/api/gatherings/${id}/guests/${guestId}/uncheckin`, {
      method: 'POST',
    }),
  batchCheckinGuests: (id: string, guestIds: string[]) => {
    const body = new URLSearchParams()
    for (const guestId of guestIds) {
      body.append('guest_id', guestId)
    }
    return request<{ checkedIn: number }>(`/api/gatherings/${id}/guests/checkin`, {
      method: 'POST',
      headers: formHeaders,
      body: body.toString(),
    })
  },
  importGuests: (id: string, form: FormData) =>
    request<{ imported: number }>(`/api/gatherings/${id}/guests/import`, {
      method: 'POST',
      body: form,
    }),
  groups: (id: string) => request<GroupsData>(`/api/gatherings/${id}/groups`),
  getGroup: (id: string, groupId: string) =>
    request<{ id: string; name: string; memberCount: number }>(
      `/api/gatherings/${id}/groups/${groupId}`,
    ),
  createGroup: (id: string, body: string) =>
    request<{ id: string; name: string }>(`/api/gatherings/${id}/groups`, {
      method: 'POST',
      headers: formHeaders,
      body,
    }),
  updateGroup: (id: string, groupId: string, body: string) =>
    request<{ id: string; name: string }>(`/api/gatherings/${id}/groups/${groupId}`, {
      method: 'PUT',
      headers: formHeaders,
      body,
    }),
  deleteGroup: (id: string, groupId: string) =>
    request<void>(`/api/gatherings/${id}/groups/${groupId}`, { method: 'DELETE' }),
  moveGroup: (id: string, groupId: string, direction: 'up' | 'down') =>
    request<GroupsData>(`/api/gatherings/${id}/groups/${groupId}/move`, {
      method: 'POST',
      headers: formHeaders,
      body: new URLSearchParams({ direction }).toString(),
    }),
  groupMembers: (id: string, groupId: string) =>
    request<GroupMembersData>(`/api/gatherings/${id}/groups/${groupId}/members`),
  saveGroupMembers: (id: string, groupId: string, guestIds: string[]) => {
    const body = new URLSearchParams()
    for (const guestId of guestIds) {
      body.append('guest_ids', guestId)
    }
    return request<{ memberCount: number }>(
      `/api/gatherings/${id}/groups/${groupId}/members`,
      {
        method: 'PUT',
        headers: formHeaders,
        body: body.toString(),
      },
    )
  },
  seating: (id: string) => request<SeatingData>(`/api/gatherings/${id}/seating`),
  seatGuest: (id: string, guestId: string, tableId: string) =>
    request<void>(`/api/gatherings/${id}/seating/${guestId}`, {
      method: 'PUT',
      headers: formHeaders,
      body: new URLSearchParams({ table_id: tableId }).toString(),
    }),
  gifts: (id: string) => request<GiftsData>(`/api/gatherings/${id}/gifts`),
  getGift: (id: string, giftId: string) =>
    request<GiftItem>(`/api/gatherings/${id}/gifts/${giftId}`),
  createGift: (id: string, body: string) =>
    request<GiftItem>(`/api/gatherings/${id}/gifts`, {
      method: 'POST',
      headers: formHeaders,
      body,
    }),
  updateGift: (id: string, giftId: string, body: string) =>
    request<GiftItem>(`/api/gatherings/${id}/gifts/${giftId}`, {
      method: 'PUT',
      headers: formHeaders,
      body,
    }),
  deleteGift: (id: string, giftId: string) =>
    request<void>(`/api/gatherings/${id}/gifts/${giftId}`, { method: 'DELETE' }),
  prizes: (id: string) => request<PrizesData>(`/api/gatherings/${id}/prizes`),
  getPrize: (id: string, prizeId: string) =>
    request<PrizeItem>(`/api/gatherings/${id}/prizes/${prizeId}`),
  createPrize: (id: string, body: string) =>
    request<PrizeItem>(`/api/gatherings/${id}/prizes`, {
      method: 'POST',
      headers: formHeaders,
      body,
    }),
  updatePrize: (id: string, prizeId: string, body: string) =>
    request<PrizeItem>(`/api/gatherings/${id}/prizes/${prizeId}`, {
      method: 'PUT',
      headers: formHeaders,
      body,
    }),
  deletePrize: (id: string, prizeId: string) =>
    request<void>(`/api/gatherings/${id}/prizes/${prizeId}`, { method: 'DELETE' }),
  // 清單上的操作（切換狀態、抽出一位、取消中獎）回傳換新後的整份清單，
  // 頁面直接以它換掉舊資料。
  setPrizeStatus: (id: string, prizeId: string, status: string) =>
    request<PrizesData>(`/api/gatherings/${id}/prizes/${prizeId}/status`, {
      method: 'POST',
      headers: formHeaders,
      body: new URLSearchParams({ status }).toString(),
    }),
  drawPrizeWinner: (id: string, prizeId: string) =>
    request<PrizesData>(`/api/gatherings/${id}/prizes/${prizeId}/draw`, {
      method: 'POST',
      headers: formHeaders,
      body: '',
    }),
  cancelPrizeWinner: (id: string, prizeId: string, winnerId: string) =>
    request<PrizesData>(`/api/gatherings/${id}/prizes/${prizeId}/winners/${winnerId}`, {
      method: 'DELETE',
    }),
  importPrizes: (id: string, form: FormData) =>
    request<{ imported: number }>(`/api/gatherings/${id}/prizes/import`, {
      method: 'POST',
      body: form,
    }),
}
