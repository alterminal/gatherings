// 品牌標誌：圖標沿用 public/favicon.svg（單一來源，favicon 與站內標誌
// 永遠一致），旁邊是站名文字。外層連結（Link 或 <a>）由使用處提供，
// 這裡只負責圖標與站名的排版。
import { cx } from '../ui'

export function Logo({ className }: { className?: string }) {
  return (
    <span className={cx('flex items-center gap-2', className)}>
      <img src="/favicon.svg" alt="" width="24" height="24" className="h-6 w-6 shrink-0" />
      <span className="text-lg font-bold tracking-tight">Gatherings</span>
    </span>
  )
}
