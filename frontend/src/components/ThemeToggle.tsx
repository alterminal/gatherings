import { useTheme, themeIcon, themeTitle } from '../theme'
import { btnGhostCompact } from '../ui'

// 主題切換鈕：圖示隨目前選擇變化（◐ 跟隨系統／☀ 淺色／☾ 深色）。
export function ThemeToggle({ className }: { className?: string }) {
  const [choice, cycle] = useTheme()
  return (
    <button
      type="button"
      className={className ?? btnGhostCompact}
      onClick={cycle}
      aria-label={`切換主題（目前：${themeTitle(choice)}）`}
      title={themeTitle(choice)}
    >
      {themeIcon(choice)}
    </button>
  )
}
