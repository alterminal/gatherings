// 共用樣式常數：按鈕、卡片、欄位與提示的 Tailwind 類別集中在這裡，
// 語意與既有 Go 頁面的 .btn / .btn-ghost / .card / .alert 對應。
export function cx(...classes: Array<string | false | null | undefined>): string {
  return classes.filter(Boolean).join(' ')
}

export const cardClass =
  'rounded-2xl border border-neutral-200 bg-white p-6 shadow-sm dark:border-neutral-800 dark:bg-neutral-900'

export const btnInline =
  'inline-flex items-center justify-center gap-1 rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white transition-colors hover:bg-indigo-700 disabled:cursor-default disabled:opacity-50 dark:bg-indigo-300 dark:text-neutral-950 dark:hover:bg-indigo-200'
export const btnInlineCompact = `${btnInline} px-3 py-1.5 text-xs`

export const btnGhost =
  'inline-flex items-center justify-center gap-1 rounded-lg border border-neutral-300 bg-white px-4 py-2 text-sm font-medium text-neutral-800 transition-colors hover:bg-neutral-100 disabled:cursor-default disabled:opacity-45 dark:border-neutral-700 dark:bg-neutral-900 dark:text-neutral-100 dark:hover:bg-neutral-800'
export const btnGhostCompact = `${btnGhost} px-3 py-1.5 text-xs`

export const btnDanger =
  'inline-flex items-center justify-center gap-1 rounded-lg border border-red-300 bg-white px-4 py-2 text-sm font-medium text-red-700 transition-colors hover:bg-red-50 disabled:cursor-default disabled:opacity-45 dark:border-red-500/40 dark:bg-neutral-900 dark:text-red-300 dark:hover:bg-red-500/10'
export const btnDangerCompact = `${btnDanger} px-3 py-1.5 text-xs`

export const inputClass =
  'w-full rounded-lg border border-neutral-300 bg-white px-3 py-2.5 text-sm text-neutral-900 outline-none placeholder:text-neutral-400 focus:border-indigo-500 focus:ring-2 focus:ring-indigo-500/30 dark:border-neutral-700 dark:bg-neutral-900 dark:text-neutral-100 dark:placeholder:text-neutral-500'

export const labelClass = 'mb-1.5 block text-sm font-semibold'

export const hintClass = 'text-xs text-neutral-500 dark:text-neutral-400'

export const alertClass =
  'mb-4 rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800 dark:border-red-500/40 dark:bg-red-500/10 dark:text-red-300'

export const alertOkClass =
  'mb-4 rounded-xl border border-emerald-200 bg-emerald-50 px-4 py-3 text-sm text-emerald-800 dark:border-emerald-500/40 dark:bg-emerald-500/10 dark:text-emerald-300'

export const listHeadClass = 'mb-6 flex flex-wrap items-start justify-between gap-3'

export const subClass = 'mt-1 text-sm text-neutral-500 dark:text-neutral-400'
