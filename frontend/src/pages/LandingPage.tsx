// 登入首頁（/landing）：匿名訪客的門面，介紹系統功能並提供登入入口。
// 已登入者由 App 轉回 /gatherings。內容與原本的 Go 樣板一致。
import { Link } from 'react-router'
import { ThemeToggle } from '../components/ThemeToggle'
import { btnGhost, btnGhostCompact, btnInline, cardClass } from '../ui'

const features = [
  {
    title: '活動管理',
    body: '為每場婚宴、年會或尾牙建立獨立活動，擁有權彼此隔離；可上傳封面、簽到頁背景與大屏背景，並調整大屏文字顏色與中獎煙花效果。',
  },
  {
    title: '賓客管理',
    body: '建立賓客與簽到帳密（可自動產生），名單可用 Excel 範本一次匯入上千筆；任何一列有誤整批不匯入，並列出錯誤列號。',
  },
  {
    title: '桌次與座位',
    body: '用名稱範本批量建桌（例如「第{n}桌」），再把賓客指派入座或移桌；各桌人數與超額狀態一目瞭然，未入座名單集中在下方。',
  },
  {
    title: '門口 QR 自助簽到',
    body: '列印一張全場共用的簽到 QR 貼在門口；賓客用手機輸入自己的簽到帳密即完成簽到，重複掃描直接顯示原本的簽到卡。',
  },
  {
    title: '禮金簿',
    body: '逐筆登記禮金金額或實物禮物，可連結到賓客（禮到人未到也記得住）；依登記順序排列並即時統計禮金合計。',
  },
  {
    title: '抽獎控制',
    body: '主辦方用手機操作，滑動即可抽出一位；抽獎池是已簽到且尚未中獎的賓客，一人最多中獎一次，名額抽滿自動停止。',
  },
  {
    title: '抽獎大屏',
    body: '投影用的全螢幕頁面，沒有導覽列與按鈕；獎項狀態與中獎結果以 SSE 即時跟上，中獎者姓名與帳號直接上屏，配上煙花動畫。',
  },
  {
    title: '現場總覽',
    body: '一頁掌握活動狀態、簽到進度、座位入座與超額桌次、禮金筆數與合計、獎項名額與已抽出人數，以及最新簽到名單。',
  },
  {
    title: '活動匯出與匯入',
    body: '整場活動可下載為 JSON，包含設定、桌次、群組、賓客與禮金；上傳後以單一交易建立成新活動，方便備份或沿用去年的流程。',
  },
]

const steps = [
  { title: '事前準備', body: '建立活動、匯入賓客、排好桌次，印出門口 QR 海報。' },
  { title: '開場簽到', body: '賓客掃碼輸入帳密簽到，現場總覽即時跳出最新名單。' },
  { title: '抽獎上屏', body: '投影大屏放著，主辦方在手機上滑動抽獎，中獎結果同步上屏。' },
]

export function LandingPage() {
  return (
    <div className="min-h-svh bg-neutral-50 text-neutral-900 dark:bg-neutral-950 dark:text-neutral-100">
      <div className="mx-auto max-w-5xl px-4 pb-16 sm:px-6">
        <header className="flex items-center justify-between py-5">
          <Link to="/landing" className="text-lg font-bold tracking-tight">
            Gatherings
          </Link>
          <div className="flex items-center gap-2">
            <ThemeToggle className={btnGhostCompact} />
            <a className={btnInline} href="/login">
              登入
            </a>
          </div>
        </header>

        <section className="pt-8 pb-10 sm:pt-16">
          <p className="text-sm font-semibold tracking-widest text-indigo-600 dark:text-indigo-300">
            婚禮 · 年會 · 尾牙
          </p>
          <h1 className="mt-3 text-4xl leading-tight font-bold tracking-tight sm:text-5xl">
            把活動現場的事，一次準備好
          </h1>
          <p className="mt-5 max-w-2xl text-lg leading-relaxed text-neutral-600 dark:text-neutral-300">
            從建立活動、發放簽到帳密，到門口 QR 自助簽到、桌次座位、禮金登記，
            一路到抽獎控制與投影大屏——全部在同一個自架服務裡完成，
            活動當天不依賴外部 SaaS。
          </p>
          <div className="mt-7 flex flex-wrap items-center gap-3">
            <a className={btnInline} href="/login">
              使用 SSO 帳號登入
            </a>
            <a className={btnGhost} href="#features">
              看看有哪些功能
            </a>
          </div>
          <p className="mt-4 text-sm text-neutral-500 dark:text-neutral-400">
            沒有帳號？首次登入會自動建立，直接使用公司 SSO 即可。
          </p>
        </section>

        <section id="features" className="py-10">
          <h2 className="text-2xl font-bold tracking-tight">現場需要的，都在這裡</h2>
          <ul className="mt-6 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            {features.map((feature) => (
              <li key={feature.title} className={cardClass}>
                <h3 className="text-base font-semibold">{feature.title}</h3>
                <p className="mt-2 text-sm leading-relaxed text-neutral-600 dark:text-neutral-300">
                  {feature.body}
                </p>
              </li>
            ))}
          </ul>
        </section>

        <section className="py-10">
          <h2 className="text-2xl font-bold tracking-tight">活動當天的節奏</h2>
          <ol className="mt-6 grid gap-4 sm:grid-cols-3">
            {steps.map((step, index) => (
              <li key={step.title} className={cardClass}>
                <span className="text-xs font-semibold text-indigo-600 dark:text-indigo-300">
                  步驟 {index + 1}
                </span>
                <h3 className="mt-1 text-base font-semibold">{step.title}</h3>
                <p className="mt-2 text-sm leading-relaxed text-neutral-600 dark:text-neutral-300">
                  {step.body}
                </p>
              </li>
            ))}
          </ol>
        </section>

        <footer className="mt-8 flex flex-wrap items-center justify-between gap-4 border-t border-neutral-200 pt-8 dark:border-neutral-800">
          <p className="text-sm text-neutral-600 dark:text-neutral-400">
            活動即將開始？用 SSO 帳號登入就能建立第一場活動。
          </p>
          <a className={btnInline} href="/login">
            登入開始
          </a>
        </footer>
      </div>
    </div>
  )
}
