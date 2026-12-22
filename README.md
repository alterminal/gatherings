# gatherings

活動現場工具系統 —— 為婚禮、年會、尾牙等實體活動提供簽到與抽獎等現場互動功能的 Web 應用程式。

## 專案願景

主辦方建立一場活動後，賓客可以透過手機完成簽到，主辦方能在現場大螢幕上即時掌握人數，並以已簽到名單為抽獎池進行抽獎。目標是單一自架服務、部署簡單，活動當天不依賴外部 SaaS。

## 功能狀態

| 功能 | 狀態 | 說明 |
|---|---|---|
| OIDC 單一登入 | ✅ 已完成 | Authorization Code Flow + PKCE (S256)，首次登入自動建立帳號 |
| 本機帳號密碼登入 | ✅ 已完成 | 沒有網路、無法使用 SSO 時，開啟 `/local-login` 以帳號密碼登入（bcrypt 雜湊比對）；首次啟動時若尚無 `local` 帳號會自動建立（預設密碼 `KHbjb374MS5LE6DD`），既有帳號的密碼不會被重設；OIDC 無法連線時服務仍可啟動，只停用 SSO 入口 |
| 登入首頁 | ✅ 已完成 | 未登入時自動導向 `/landing` 介紹頁：說明活動管理、賓客與座位、門口 QR 簽到、禮金、抽獎控制與大屏等功能，並提供 SSO 登入入口；已登入者開啟 `/landing` 會回到我的活動 |
| 活動管理 | ✅ 已完成 | 建立／編輯／刪除自己的活動，擁有權隔離；可設定活動時區（IANA 名稱如 `Asia/Taipei`，開始與結束時間以該時區輸入與顯示，未設定則沿用伺服器時區）、抽獎大屏的文字顏色（未設定則沿用預設配色）、是否在大屏右下角顯示門口簽到 QR（預設不顯示，開著的大屏會隨設定即時顯示或隱藏）與中獎煙花大小（0.5–2 倍的散開範圍，未設定為 1）、火花數（每個爆點 12–200 顆，未設定為 48）及火花大小（每顆火花 0.5–3 倍粗細，未設定為 1）；可自訂簽到頁兩個欄位的標籤，用來提示賓客該輸入什麼（未設定則顯示「簽到帳號」「簽到密碼」） |
| 活動圖片 | ✅ 已完成 | 每場活動可上傳封面、簽到頁背景與大屏背景（PNG／JPEG／WebP／GIF，單張上限 10 MB，檔案存於資料庫），依用途分區顯示縮圖與檔名、可逐張刪除；封面只保留一張，重新上傳取代舊封面；背景依上傳順序排列；大屏背景會套用為抽獎大屏背景（取順序第一張，畫面以淡白遮罩維持文字可讀，螢幕開啟中換圖也會即時換上）；刪除圖片或刪除活動皆連帶刪除其檔案 |
| 桌次管理 | ✅ 已完成 | 每場活動可建立桌次（名稱、座位數、順序），依順序排列、總座位數統計；批量新增以名稱範本（如 第{n}桌）一次建立多桌，編號與順序自動接續 |
| 賓客管理 | ✅ 已完成 | 每場活動可建立賓客與簽到帳號、明文簽到密碼（皆可留空自動產生），帳號與密碼顯示於列表供主辦方發放；名單可下載 Excel 範本後批量匯入（單次上限 1000 位，任一列有誤整批不匯入並列出列號；桌次欄填寫既有桌次名稱可同時入座，留空則未入座待座位安排；查無桌次名稱時該列列出錯誤、整批不匯入）；列表可以簽到帳號關鍵字（不分大小寫、部分比對，`q` 參數）與簽到狀態（已簽到／未簽到，`status` 參數）搜尋，兩者可並用，搜尋中仍顯示整場的總數與已簽到數，簽到、刪除與重新整理等原地更新都會帶著篩選條件 |
| 賓客群組 | ✅ 已完成 | 每場活動可建立群組（名稱不可重複）並勾選賓客加入，一位賓客可同時屬於多個群組；群組列表以 ↑ ↓ 調整顯示順序，這份順序同時決定抽獎控制頁的群組按鈕與獎品的限定群組選單，並隨活動匯出／匯入保留（舊檔案依群組在檔案中的排列順序編號） |
| 座位安排 | ✅ 已完成 | 座位安排頁可將賓客指派至桌次、移桌或取消入座；各桌顯示入座人數，超過座位數以紅字提示（不擋儲存），未入座賓客集中於下方；刪除桌次時賓客自動回到未入座 |
| 現場總覽 | ✅ 已完成 | 每場活動的現場看板：切換未開始／已開始／抽獎中／已結束、簽到進度與比例、座位入座與超額桌次、禮金筆數與合計、獎項名額與已抽出中獎人數、最新簽到名單；並可開啟簽到 QRCode 頁（新分頁）列印全場共用的門口簽到 QR；其餘現場控制功能將陸續加入 |
| 簽到 | 🚧 部分完成 | 主辦方可於賓客管理頁標記／取消簽到，並可勾選多位賓客批量簽到（同一時間戳、已簽到者保留原時間）；統計與最新名單顯示於現場總覽；賓客自助簽到頁已完成：掃描門口 QR 以簽到金鑰開啟 `/checkin/{key}` 顯示活動資訊，輸入該活動賓客的簽到帳號與密碼完成簽到（重複簽到保留原時間；僅活動狀態為已開始或抽獎中時可簽到，未開始或已結束時拒絕並提示，已簽到的賓客仍可查看原砒到卡），簽到成功後發給賓客專屬 JWT（`/checkin` 作用域 cookie）保持登入，重新開啟連結直接顯示自己的簽到卡，無需再輸入帳號密碼；簽到金錦每場活動一把、全場共用，於開啟 QR 頁時自動補發且沿用不換（海報印了不會失效） |
| 禮物登記 | ✅ 已完成 | 禮金簿：逐筆登記禮金（整數金額）或實物禮物（描述），至少填一項；送禮人可連結賓客名單（可不連，禮到人未到），依登記順序排列並統計禮金合計；刪除賓客僅解連不刪帳 |
| 抽獎 | ✅ 已完成 | 獎品管理：每場活動可建立獎項（名稱、名額 1–9999、抽獎順序），依順序排列並統計總名額，可下載 Excel 範本批量匯入（單次上限 1000 個，順序留空依序排最後，任一列有誤整批不匯入並列出列號）；每個獎項帶抽獎狀態（等待／等待抽獎／正在抽獎／已抽完）於列表手動切換；中獎抽出：獎項列表的「抽出一位」以該活動已簽到且向未中獎的賓客為池（一人最多中獎一次，由資料庫唯一鍵保證）後端隨機抽一位寫入中獎紀錄，名額抽滿或池空時拒抽並提示；中獎名單依抽出順序顯示於獎品管理（各獎項已抽 n/m、可逐一取消重抽）、抽獎控制頁與抽獎大屏（中獎者實時上屏，名額未滿持續滾動、抽滿定格），各處都在中獎者姓名下方以小字標示其帳號，供同名賓客辨識；抽獎大屏：投影用全螢幕頁面，無導航欄與控制按鈕，只顯示正在抽獎的獎項（其餘時間畫面僅留背景圖，不顯示活動名稱），開啟「大屏簽到 QR 碼」後右下角另顯示全場共用的門口簽到 QR（與 QRCode 頁同一條連結，任何階段都在，讓晚到的賓客對著投影幕掃碼），以 SSE 即時跟隨獎項狀態與中獎結果自動更新，簽到 QR 開關也隨推送換上（顯示時由下浮入、隱藏時先淡出縮小再消失，不會瞬間冒出或消失）；抽獎控制頁供主辦方以手機操作（滑動抽出一位、長按切換群組、按「隨機下一份」從還沒抽完且仍有可抽賓客的獎項中隨機挑一份上台，一樣切換為「正在抽獎」並讓原在台上的獎項下台），同樣以 SSE 即時更新；大屏對這樣挑出的獎項演挑獎動畫：卡片進場時獎項名稱先在還沒抽的獎項之間快轉，停下來才落在抽中的那一份，手動切換的獎項則照一般進場，不演這段 |
| 測試數據 | ✅ 已完成 | 測試數據頁集中放置所有產生測試資料的功能：隨機生成賓客（一次 1–100 位，三字中文姓名不重複抽）與隨機生成獎項（一次 1–30 個，名額 1–3），從側邊欄的「測試數據」進入；名字在瀏覽器端抽，逐一呼叫既有的建立 API 新增，簽到帳密與獎項順序仍由伺服器產生；原本放在賓客管理與獎品管理頁的產生器已移除 |
| 活動匯出／匯入 | ✅ 已完成 | 活動設定頁可將整場活動下載為 JSON（活動設定、桌次、群組、賓客含簽到帳密與座位、禮金紀錄）；「我的活動」頁可上傳該檔，以單一交易建立成一場新活動，任一項資料有誤整批不匯入並列出位置與原因；簽到狀態、獎項與中獎結果不含在內 |
| 健康檢查 | ✅ 已完成 | `/healthz`（liveness，不碰資料庫）與 `/readyz`（readiness，ping 資料庫）供 Kubernetes 探針使用；部署設定（含 startup／liveness／readiness 探針、零中斷滾動更新）維護在 `deploy/k8s/gatherings.yaml` |
| 深色模式 | ✅ 已完成 | 介面配色改走一組語意化 CSS 變數，預設跟隨作業系統的深淺色偏好（`prefers-color-scheme`）：深色底用亮靛藍強調色、填滿的按鈕印近黑字，文字與底色的對比皆在 WCAG AA（4.5:1）以上；也可在側邊欄頁尾、未登入頁首、登入首頁與抽獎控制頁的 ◐ 鈕切換「跟隨系統／淺色／深色」，選擇存在瀏覽器（localStorage），換頁、大屏與簽到頁都跟著走，並在頁面載入前套用以免閃一下淺色；大屏簽到 QR 卡固定白底深碼，不隨主題換色 |

## 技術棧

- **語言**：Go 1.26（stdlib `net/http`，Go 1.22+ method routing，不使用框架）
- **資料庫**：PostgreSQL 或 SQLite（`DATABASE_DRIVER` 切換）+ GORM（啟動時 AutoMigrate）；SQLite 使用純 Go 驅動 [glebarez/sqlite](https://github.com/glebarez/sqlite)，不需 CGO
- **認證**：[go-oidc](https://github.com/coreos/go-oidc) + [oauth2](https://pkg.go.dev/golang.org/x/oauth2)，OIDC Provider 登入；另有本機帳號密碼登入（`/local-login`，bcrypt）供無網路的在地啟動使用
- **登入權杖**：[golang-jwt/jwt](https://github.com/golang-jwt/jwt)——HS256 JWT 存於 HttpOnly cookie（無 server 端狀態、重啟不失效、有效期 7 天），亦可用 `Authorization: Bearer` 帶入；主辦方與賓客各有獨立 cookie 與 issuer（`gatherings`／`gatherings/guest`），兩種權杖互不相通，賓客權杖僅作用於 `/checkin` 路徑
- **前端**：已逐步改為前後端分離的 React 單頁應用（`frontend/`，React + TypeScript + Vite，pnpm 管理，Tailwind CSS，路由使用 react-router）。目前登入首頁、我的活動、活動建立／編輯、現場總覽、活動圖片、桌次管理、賓客管理（列表、新增／編輯、匯入）、賓客群組（列表、新增／編輯、管理成員）、座位安排、禮物登記（列表、新增／編輯）、獎品管理（列表、新增／編輯、匯入）與測試數據由 React 以 `/api/...` JSON API 實作，其餘頁面（大屏、抽獎控制、簽到 QR、活動匯入、登入頁與賓客自助簽到頁）仍是 server-rendered HTML（`embed.FS` 內嵌模板）；抽獎大屏與抽獎控制頁另以 Server-Sent Events 接收即時更新。`pnpm build` 的產物（`frontend/dist`）以 `go:embed` 內嵌進 Go 二進位，由 Go 直接提供，Dockerfile 也含前端建置階段
- **QR Code**：[go-qrcode](https://github.com/skip2/go-qrcode)（產生簽到連結的 QR PNG）

## 快速開始

### 前置需求

- Go 1.26+
- PostgreSQL（本機開發使用 5432 port）；或改用 SQLite，不需另外安裝資料庫

### 設定

```bash
cp .env.example .env
# 編輯 .env 填入 OIDC client 憑證，並產生 JWT 簽章金鑰：
openssl rand -hex 32
```

工作目錄下的 `.env` 會被優先讀取：檔案中有的變數會覆蓋程序環境變數（即使 shell 已 `export` 同名變數），因此只要 `.env` 存在，它就是唯一的設定來源；沒有 `.env` 時才完全依賴環境變數。

先在 PostgreSQL 建立資料庫：

```sql
CREATE DATABASE gatherings_dev;
```

若改用 SQLite，在 `.env` 設定 `DATABASE_DRIVER=sqlite`，`DATABASE_URL` 填資料庫檔案路徑（如 `gatherings.db`），檔案不存在時會自動建立。連線預設開啟外鍵約束、WAL 與 `busy_timeout`，交易以 `BEGIN IMMEDIATE` 開始（SQLite 沒有 `SELECT ... FOR UPDATE`，靠交易寫鎖序列化抽獎等讀後寫流程）；需要時可在路徑後以 `?_pragma=...`、`_txlock=...` 覆寫。SQLite 適合單機、單一程序的小型部署；多實例或高併發寫入請用 PostgreSQL。

### 啟動

```bash
go run ./cmd/server
```

伺服器會啟動在 `http://localhost:3000`，並自動執行資料庫遷移。沒有網路時 OIDC discovery 會失敗，伺服器仍會啟動（記錄一則警告並停用 SSO），此時改開 `http://localhost:3000/local-login`，以首次啟動自動建立的本機帳號 `local`／`KHbjb374MS5LE6DD` 登入。

### 前端開發

`frontend/` 為前後端分離的前端專案（React + TypeScript + Vite），使用 pnpm 管理：

```bash
cd frontend
pnpm install
pnpm dev      # 開發伺服器，預設 http://localhost:5173
pnpm build    # 型別檢查與正式建置，輸出到 frontend/dist
pnpm lint     # Oxlint 檢查
```

Go 伺服器以 `go:embed` 內嵌 `frontend/dist` 並直接提供（`index.html` 走 SPA 路由、`/assets/` 是帶雜湊檔名的靜態檔）；尚未建置前端時 `go build` 仍可通過，瀏覽器會看到提示先執行 `pnpm build` 的頁面。本機要看到完整前端請先 `cd frontend && pnpm build`，再回根目錄 `go run ./cmd/server`，開啟 `http://localhost:3000`；建置後改前端原始碼要重新 `pnpm build` 才會反映到 Go 伺服器。

### Docker 部署

```bash
docker compose up -d --build
```

[`docker-compose.yml`](docker-compose.yml) 會一起啟動應用程式與 PostgreSQL（資料存於 named volume `db-data`）。環境變數寫在同目錄的 `.env`，compose 會自動讀取；只有 `JWT_SECRET`（簽章金鑰）必填（沒填時改用舊名 `SESSION_SECRET`），`OIDC_*` 四項全留空也能啟動，此時 SSO 停用，改開 `/local-login` 登入；`APP_PORT` 可改對外 port（預設 `3000`）。

單獨建置／執行 image：

```bash
docker build -t gatherings .
docker run --rm -p 3000:3000 --env-file .env \
  -e DATABASE_URL=postgres://postgres:postgres@host.docker.internal:5432/gatherings_dev \
  gatherings
```

### Kubernetes 部署

[`deploy/k8s/gatherings.yaml`](deploy/k8s/gatherings.yaml) 是線上的單一來源：namespace、Deployment、Service 與 Ingress（`gatherings.alterminal.com`，cert-manager 簽憑證、Traefik 轉 HTTPS）。機密不放 repo，全部來自同 namespace 的 secret `gatherings-env`（`DATABASE_URL`、`JWT_SECRET`、`OIDC_*`、`PORT`）。

```bash
kubectl apply -f deploy/k8s/gatherings.yaml
kubectl -n gatherings rollout status deploy/gatherings
```

Deployment 的映像標記寫死 `:main`，`kubectl apply` 在 manifest 沒變時不會觸發滾動更新（`imagePullPolicy: Always` 也只在 pod 啟動時生效），所以過去推完映像要手動重啟 Deployment。**現在這一步由 CI/CD 接手**：`.gitea/workflows/docker-build.yml` 的 `deploy` job 在 `build-and-push` 成功後，用 `kubectl set image` 把本次建置的**不可變** `sha-<commit>` 標籤套上 Deployment，再等 `kubectl rollout status` 完成，不需要人工介入。`deploy` job 有 job 級 `concurrency`（group `deploy-k3s`、`cancel-in-progress: false`）：main 連續推送時部署會排隊依序執行，不會互相覆蓋。

會刻意部署 `sha-<commit>` 而不是 `:main` ＋ `rollout restart`：`:main` 是會變動的標籤，restart 有可能拉到別人剛推上去、還沒經過這次 CI 驗證的映像；固定成 sha 標籤後「上線的映像＝這次 CI 建置的 commit」可對照，也才能用 `kubectl rollout undo`／手動觸發 workflow 回滾。

四點要留意：

- manifest 裡的 image 仍是 `:main`（repo 是 manifest 的單一來源），CD 跑完 live 的 image 會變成 `sha-<commit>`。若手動 `kubectl apply -f deploy/k8s/gatherings.yaml`，image 會被蓋回 `:main`，這時要再部署一次才會拉到目標映像。
- 需要手動發布或回滾時，在 Actions 頁面對 `Docker Build, Push & Deploy` 觸發 workflow dispatch，`image_tag` 填既有標籤（例如 `sha-4f26c30f…`）即直接套用該映像——登錄 registry、metadata 與建置推送步驟會跳過（那些標籤早就推過了），幾秒鐘內完成回滾；`image_tag` 留空則照常先建置本次 commit 的映像再部署。
- `rollout status` 逾時（300 秒）失敗時，`deploy` job 會自動 `kubectl rollout undo` 回上一版並讓該 run 顯示失敗，change-cause 會標註 `ROLLBACK`；不會把壞映像留在 Deployment spec 上等人發現。若連 undo 都失敗，日誌會輸出 `::error::` 提示人工處理。
- 部署失敗的當下舊 pod 仍持續服務（`maxUnavailable: 0`），線上中斷與失敗部署是兩件事；但要盡速重新 dispatch 正確映像或修復 CI，避免之後 pod 重建時才拉不到映像。

```bash
kubectl -n gatherings rollout history deploy/gatherings      # 每次部署的 run/commit 記在 change-cause
kubectl -n gatherings rollout undo deploy/gatherings         # 回滾到上一版
kubectl -n gatherings rollout status deploy/gatherings
```

三個探針各司其職，不要合併成一個：`startupProbe` 打 `/healthz`，啟動期（資料庫遷移、seed、OIDC discovery）最多有 60 秒，通過前 `livenessProbe` 不生效，慢啟動不會被當成死掉而反覆重啟；`livenessProbe` 也打 `/healthz`，只看行程是否還活著（資料庫掛掉時重啟沒有幫助）；`readinessProbe` 打 `/readyz`，資料庫 ping 不通就把 pod 移出 Service endpoints，但保留行程等資料庫回來。部署策略是 `maxSurge: 1`、`maxUnavailable: 0`：先起新 pod、等 readiness 通過才停舊的，部署期間不中斷服務。

## 環境變數

設定來源優先序：工作目錄的 `.env` 檔案 > 程序環境變數；兩者皆未提供時才使用程式內建預設（目前僅 `PORT=3000`）。Docker image 不含 `.env`（已列入 `.dockerignore`），容器內設定一律由 compose／`--env-file` 注入。

| 變數 | 說明 | 範例 |
|---|---|---|
| `PORT` | HTTP 監聽 port（預設 `3000`） | `3000` |
| `DATABASE_DRIVER` | 資料庫驅動：`postgres`（預設）或 `sqlite` | `sqlite` |
| `DATABASE_URL` | PostgreSQL 連線字串；SQLite 時為資料庫檔案路徑 | `postgres://postgres:postgres@127.0.0.1:5432/gatherings_dev`、`gatherings.db` |
| `JWT_SECRET` | 登入 JWT 的 HS256 簽章金鑰，必填（`openssl rand -hex 32`；相容舊名 `SESSION_SECRET`） | |
| `OIDC_WELL_KNOWN` | OIDC discovery 文件 URL，須以 `/.well-known/openid-configuration` 結尾；選填，與其餘 `OIDC_*` 全填才啟用 SSO | `https://example.com/.well-known/openid-configuration` |
| `OIDC_CLIENT_ID` | OIDC client ID；選填 | |
| `OIDC_CLIENT_SECRET` | OIDC client secret；選填 | |
| `OIDC_REDIRECT_URL` | 登入回呼網址；選填 | `http://localhost:3000/callback` |

## 路由

| 路由 | 行為 |
|---|---|
| `GET /` 、 `GET /gatherings` | 我的活動列表（React SPA；未登入由前端轉到 `/landing`，資料來自 `GET /api/gatherings`） |
| `GET /landing` | 登入首頁（React SPA；已登入者由前端轉回 `/`） |
| `GET /gatherings/new` | 建立活動表單（React SPA，送出 `POST /api/gatherings`） |
| `GET /gatherings/{id}/edit` | 編輯活動表單（React SPA，非本人或不存在由 API 回 404） |
| `GET /api/session` | 登入狀態：`{"signedIn":bool,"label":string}`；匿名者不算錯誤 |
| `GET /api/gatherings` 、 `POST /api/gatherings` | 我的活動 JSON 列表與新增活動：欄位與驗證同原本表單，成功回 201 與活動內容，驗證失敗回 422 `{"error":"..."}`；未登入回 401 |
| `GET /api/gatherings/{id}` 、 `PUT ...` 、 `DELETE ...` | 單一活動的讀取／更新／刪除（非本人或不存在回 404；刪除一併刪除其圖片與圖片檔案） |
| `GET /api/gatherings/{id}/dashboard` | 現場總覽 JSON：活動狀態、簽到進度、座位入座與超額桌次、禮金合計、獎項名額與最新簽到名單 |
| `POST /api/gatherings/{id}/status` | 切換活動狀態為未開始／已開始／抽獎中／已結束；非法值回 404 |
| `GET /gatherings/{id}/images` | 活動圖片頁（React SPA，資料來自 `GET /api/gatherings/{id}/images`） |
| `GET /api/gatherings/{id}/images`　`POST` | 圖片列表（依用途分組、含縮圖網址與檔案資訊）與上傳：用途必填，檔案需為 PNG／JPEG／WebP／GIF（以內容偵測，不信任瀏覽器宣告）且不大於 10 MB；封面重新上傳會取代舊封面；驗證失敗回 422 `{"error":"..."}` |
| `GET /gatherings/{id}/images/{imageID}` | 讀取圖片位元組供縮圖顯示（非本人、非該活動的圖片或不存在回 404；回應帶 `X-Content-Type-Options: nosniff`） |
| `DELETE /api/gatherings/{id}/images/{imageID}` | 刪除一張圖片及其檔案（非本人或不存在回 404） |
| `GET /gatherings/{id}/tables`　`/new`　`/batch`　`/{tid}/edit` | 桌次管理頁面（React SPA，含列表、新增、批量新增與編輯表單） |
| `GET/POST /api/gatherings/{id}/tables`　`GET/PUT/DELETE /api/gatherings/{id}/tables/{tid}`　`POST /api/gatherings/{id}/tables/batch` | 桌次 JSON API：列表（依順序列出、總座位數）、新增（順序留空時排最後）、讀取、更新（順序留空保留原值）、刪除、批量新增（名稱範本含 `{n}`，單次最多 100 桌）；驗證失敗回 422 `{"error":"..."}` |
| `GET /gatherings/{id}/groups`　`/new`　`/{groupID}/edit`　`/{groupID}/members` | 賓客群組管理頁面（React SPA，含列表、新增／編輯與管理成員；資料來自 `GET /api/gatherings/{id}/groups` 等） |
| `GET/POST /api/gatherings/{id}/groups`　`GET/PUT/DELETE /api/gatherings/{id}/groups/{groupID}`　`POST .../move`　`GET/PUT .../{groupID}/members` | 賓客群組 JSON API：列表（依主辦方排定的順序、含成員數與 ↑ ↓ 可否移動）、新增、讀取、更新、刪除（同名群組回 422；刪除時獎品的限定群組一併改回所有人）、以 ↑ ↓ 調整順序（方向 `up`／`down`，推到兩端時不變動）、成員名單與儲存（`guest_ids` 重複欄位，空選取清空）；非本人或不存在回 404 |
| `GET /gatherings/{id}/seating` | 座位安排頁面（React SPA，資料來自 `GET /api/gatherings/{id}/seating`） |
| `GET /api/gatherings/{id}/seating`　`PUT /api/gatherings/{id}/seating/{guestID}` | 座位安排 JSON API：各桌次與入座賓客、未入座名單與人數統計（入座人數按 `PersonCount` 加總，超額標示但不擋儲存）；`PUT` 以 `table_id` 指派桌次（空值改回未入座，非既有桌次或非本人回 404） |
| `GET /gatherings/{id}/dashboard`（React SPA ↗ `GET /api/gatherings/{id}/dashboard`） | 現場總覽（已遷移至 React，見上方 API 列） |
| `GET /gatherings/{id}/guests`　`/new`　`/{guestID}/edit`　`/import` | 賓客管理頁面（React SPA，含列表、新增／編輯與匯入表單；資料來自 `GET /api/gatherings/{id}/guests` 等） |
| `GET/POST /api/gatherings/{id}/guests`　`GET/PUT/DELETE /api/gatherings/{id}/guests/{guestID}`　`POST .../checkin`　`POST .../uncheckin`　`POST .../guests/checkin` | 賓客 JSON API：列表（含簽到帳號與明文簽到密碼；可用 `q` 以簽到帳號關鍵字不分大小寫部分比對，`status` 取 `checked-in` 或 `not-checked-in` 篩選簽到狀態，兩者可並用）、新增（帳號與密碼可留空自動產生）、讀取、更新（留空保留原憑證）、刪除、單筆簽到／取消簽到與批量簽到（以重複的 `guest_id` 提交勾選的賓客，一次全部標記為已簽到（同一時間）；已簽到者保留原時間，不屬於此活動的 ID 忽略，空勾選不變更任何資料）；驗證失敗回 422 `{"error":"..."}`，非本人或不存在回 404 |
| `POST /api/gatherings/{id}/guests/import` 、 `GET /gatherings/{id}/guests/import/template` | 賓客批量匯入：上傳 .xlsx 名單（姓名必填，帳號與密碼可留空自動產生，桌次填既有桌次名稱可同時入座）一次建立多位賓客；任一列有誤整批不匯入並以 422 `{"error":"...","rowErrors":[...]}` 列出列號；template 下載匯入範本 |
| `GET /gatherings/{id}/gifts`　`/new`　`/{giftID}/edit` | 禮物登記頁面（React SPA，含列表、新增／編輯；資料來自 `GET /api/gatherings/{id}/gifts` 等） |
| `GET/POST /api/gatherings/{id}/gifts`　`GET/PUT/DELETE /api/gatherings/{id}/gifts/{giftID}` | 禮物登記 JSON API：列表（依登記順序、禮金合計）、新增、讀取、更新、刪除；金額與描述至少填一項，清空表示改成另一種禮物（驗證失敗回 422；非本人或不存在回 404） |
| `GET /gatherings/{id}/prizes` 等 | 獎品管理：列表（依抽獎順序、總名額統計、各獎項抽獎狀態、各獎項中獎名單與已抽進度、抽出一位與取消中獎）、新增、編輯、刪除；名額為 1–9999 的整數，順序留空時新增排最後、編輯保留原值（非本人或不存在回 404） |
| `POST /gatherings/{id}/prizes/{prizeID}/status` | 切換獎項抽獎狀態為等待／等待抽獎／正在抽獎／已抽完；非法值回 404（非本人或不存在回 404） |
| `POST /gatherings/{id}/prizes/{prizeID}/draw` | 從此獎項抽出一位中獎者：以已簽到且尚未中獎的賓客為池後端隨機抽一位（獎項有群組或限定群組時只從其中抽），寫入中獎紀錄後轉回獎品管理；群組抽獎的獎項抽出後清空其限定群組，下一輪須重新選群組；獎項非「正在抽獎」、名額已抽完、尚未選群組或池已空時不抽出，以提示轉回（非本人或不存在回 404） |
| `POST /gatherings/{id}/prizes/{prizeID}/winners/{winnerID}/delete` | 取消一筆中獎紀錄（重抽）：名額重新計算、中獎者回到抽獎池（非本人或不存在回 404） |
| `GET /gatherings/{id}/screen` | 大屏：投影用的全螢幕頁面，無導航欄與控制按鈕，只列出狀態為正在抽獎的獎項（依抽獎順序）及其中獎名單（姓名下方以小字標示帳號），並以活動的「大屏背景」圖作為畫面背景；活動開啟「大屏簽到 QR 碼」時右下角顯示門口簽到 QR（與 QRCode 頁共用同一把金鑰，非抽獎階段也在）；名額未抽滿時卡片持續滾動可抽賓客（已簽到且未中獎）的名字、抽滿後定格於中獎者，沒有獎項正在抽獎時不顯示任何抽獎區塊，畫面只留背景圖，活動名稱也不上屏；頁面透過 SSE 自動跟隨獎項狀態、中獎結果與背景圖更新（非本人或不存在回 404） |
| `GET /gatherings/{id}/screen/events` | 大屏的 SSE 串流：連線時先送目前正在抽獎的獎項、中獎名單與背景圖，之後每當獎項狀態變更、有人中獎或取消中獎、簽到池變動或背景圖變更即推送畫面片段（非本人或不存在回 404） |
| `GET /gatherings/{id}/draw` | 抽獎控制頁（主辦方手持手機操作）：無側邊欄，只列出正在抽獎的獎項與其中獎名單、可抽人數，每張卡以滑動抽出一位；群組抽獎列出活動群組，長按切換該獎項的群組，選好的群組只算這一輪（抽出一位即清空，下一輪要重新選）；頁面透過 SSE 自動跟隨獎項上下台、群組、中獎結果、簽到池與活動狀態的變化（非本人或不存在回 404） |
| `GET /gatherings/{id}/draw/state` | 抽獎控制頁的內容片段（JSON）：與頁面同一份內容與版本，供重新整理按鈕原地更新（非本人或不存在回 404） |
| `GET /gatherings/{id}/draw/events` | 抽獎控制頁的 SSE 串流：連線時先送目前的內容片段，之後每當獎項上下台、群組變更、有人中獎或取消中獎、簽到池或活動狀態變動即推送；每次推送帶內容版本，頁面跳過自己剛換上的那一份（非本人或不存在回 404） |
| `POST /gatherings/{id}/draw/next` | 隨機下一份：從還沒抽完（等待／等待抽獎）且仍有可抽賓客的獎項中隨機挑一份切換為「正在抽獎」，原在台上的獎項照下台規則處理（名額已滿轉已抽完，否則回等待抽獎），並在該獎項記下隨機挑獎的標記供大屏演動畫；沒有其他可抽的獎項時不切換，以提示回報（非本人或不存在回 404） |
| `GET/POST /gatherings/{id}/prizes/import` 、 `GET .../import/template` | 獎品批量匯入：上傳 .xlsx 名單（獎品名稱與名額必填，順序留空依序排最後）一次建立多個獎項；任一列有誤整批不匯入並列出列號；template 下載匯入範本 |
| `GET /gatherings/{id}/testdata` | 測試數據頁：集中放置產生測試資料的功能（隨機生成賓客、隨機生成獎項）；產生器在瀏覽器端抽名字後逐一呼叫既有的建立 API，本身不儲存資料（非本人或不存在回 404） |
| `GET/POST /checkin/{key}` | 賓客自助簽到頁（無需登入）：以簽到金錦顯示對應活動的資訊，輸入該活動賓客的簽到帳號與密碼完成簽到；憲證決定簽到誰（金錦只定位活動），重複簽到保留原時間，未知金錦回 404；僅活動已開始或抽獎中時可簽到（未開始或已結束回 422 並提示，已簽到者仍顯示原砒到卡）；簽到成功後設置賓客 JWT cookie，之後再開啟同連結直接顯示簽到卡（跨活動或賓客已刪的權杖退回帳號密碼表單） |
| `POST /checkin/{key}/logout` | 清除賓客 JWT cookie 並轉回簽到頁（共享手機輪流簽到用；未知金錦回 404） |
| `GET /gatherings/{id}/qrcodes` | 簽到 QRCode 頁（非本人或不存在回 404）：全場共用一張的門口簽到 QR（活動名稱、簽到連結 QR Code 與網址），列印後張貼於入口讓所有賓客掃同一張；缺少的金鑰於開啟時自動補發，既有金鑰沿用不重發；QR 內網址依當前瀏覽器網址產生 |
| `GET /healthz` | liveness 探針（無需登入）：行程能回應即回 200 `ok`，刻意不檢查資料庫，資料庫短暫異常不會被誤判為需要重啟 |
| `GET /readyz` | readiness 探針（無需登入）：資料庫 ping 得通回 200 `ok`，否則回 503 `database unavailable`（不含連線字串等細節）；失敗時 pod 暫停收流量，行程留著等資料庫恢復 |
| `GET /login` | 登入頁，支援 `?error=` 顯示失敗訊息；頁面另提供本機帳號密碼登入入口 |
| `GET /local-login` | 本機帳號密碼登入頁（無網路時的替代方案），已登入者轉回 `/` |
| `POST /local-login` | 以 `email`（帳號）與 `password` 登入：比對有設定密碼雜湊的帳號；成功簽發登入 JWT 並轉回 `/`，失敗一律回 401 與「帳號或密碼不正確。」且不簽發 cookie |
| `GET /auth/start` | 產生 state / nonce / PKCE verifier，轉址到 OIDC provider；啟動時無法連上 provider（如無網路）則轉回 `/login?error=sso` 提示改用本機登入 |
| `GET /callback` | 驗證 state 與 ID token、佈建帳號、簽發登入 JWT |
| `POST /logout` | 清除登入 cookie |

## 資料模型

登入以 OIDC provider 為主；唯一例外是無網路時使用的本機帳號，它以 bcrypt 雜湊保存密碼（`PasswordHash`，OIDC 帳號為空）：

- **`Account`**：應用程式使用者，以 email 為唯一鍵；本機登入帳號的 email 即登入名稱（`local`），密碼只存 bcrypt 雜湊，OIDC 帳號不存密碼
- **`OIDCIdentity`**：以 `(issuer, subject)` 為登入查找鍵，連結到某個 `Account`；首次登入時依 email 自動建立或綁定帳號
- **`Gathering`**：一場實體活動（婚宴、尾牙等），由建立者（`Owner`）管理，是後續簽到與抽獎功能的掛勾點；名稱必填，時間與描述可選，活動時區（`TimeZone`，IANA 名稱如 `Asia/Taipei`，決定表單時間的解讀與顯示，未設定沿用伺服器時區），抽獎大屏的文字顏色、中獎煙花大小（`FireworksScale`，散開範圍的倍率，預設 1，範圍 0.5–2）、火花數（`FireworksSparks`，每個爆點的火花數量，預設 48，範圍 12–200）與火花大小（`FireworksSparkScale`，每顆火花畫出的粗細倍率，預設 1，範圍 0.5–3）可自訂，是否在大屏顯示簽到 QR（`ScreenQRCode`，預設關閉）也可切換，狀態（未開始／已開始／抽獎中／已結束）可由現場總覽切換，刪除帳號時連帶刪除其活動
- **`Guest`**：活動賓客名單上的一位賓客（人或一家人），不是應用程式帳號；簽到時以主辦方發放的**帳號＋明文密碼**識別——必須能讀回原文才能印在喜帖、現場告知，且僅授權「報到」這一件事——同一場活動內帳號、密碼各自唯一（一組帳號對應一位賓客），不同活動可重複使用，刪除活動時連帶刪除賓客
- **`GuestGroup`**：賓客群組（如 新郎親友、公司同事），同場活動內名稱唯一；`Position` 是主辦方在群組列表以 ↑ ↓ 排定的顯示順序（可重複、可為 0，所有列表依 `position, created_at, id` 排序，因此排序功能上線前建立的舊資料仍維持原本的建立順序），新群組接在最後；抽獎控制頁的群組按鈕、獎品的限定群組選單與活動匯出檔都照這份順序；刪除活動時連帶刪除
- **`GuestGroupMember`**：賓客與群組的多對多關聯（一列＝某位賓客在某個群組），以 `(group_id, guest_id)` 為主鍵，同一位賓客不會重複加入同一群組；刪除群組或賓客只移除關聯，另一邊保留
- **`CheckinKey`**：活動的簽到金鑰——印成門口 QR code 的不透明字串，每場活動一把、全場賓客共用（掃同一張 QR 開啟活動的簽到頁，由各賓客的帳號與密碼決定簽到誰）；全域唯一（只憑金鑰就能定位唯一活動，網址不必再帶活動 ID），以明文保存以便主辦方重新列印或產生 QR code，刪除活動時連帶刪除
- **`Gift`**：禮金簿上的一筆登記——某位送禮人的禮金（整數金額）或實物禮物（描述），兩者至少一項，由資料庫 check 約束保證；送禮人姓名逐筆寫在流水帳上（如紙本禮金簿），可另以可空的 `GuestID` 連結賓客名單（禮到人未到則不連），刪除賓客僅解連（帳目要留），刪除活動時連帶刪除
- **`Prize`**：抽獎的一個獎項——名稱（如 頭獎：iPhone 17）、名額（幾位賓客可中此獎，至少 1，由資料庫 check 約束保證）與抽獎順序（`Position`，小獎先抽、頭獎壓軸；可重複，同額依建立時間排序），以及抽獎狀態（等待／等待抽獎／正在抽獎／已抽完，新獎項預設等待，可於獎品列表手動切換；大屏只顯示正在抽獎的獎項，其餘狀態不上屏）與隨機挑獎標記（`RandomToken`：抽獎控制頁「隨機下一份」寫入的 nonce，大屏據此演挑獎動畫；手動切換會清除）；中獎名單由 Winner 紀錄構成，名額剩餘數於抽獎時即時計算不另儲存；刪除活動時連帶刪除
- **`Winner`**：抽獎的一筆中獎紀錄——某獎項於「抽出一位」時從該活動已簽到且尚未中獎的賓客中隨機抽出的一位（同一場活動每位賓客最多中獎一次，由資料庫唯一鍵保證；中獎後即退出後續抽獎池）；中獎者姓名與帳號於抽出時寫入紀錄（與禮金簿同理，刪除賓客僅解連、紀錄與姓名保留；帳號在姓名下方以小字顯示，供同名賓客辨識，舊紀錄可能沒有帳號），依抽出時間排序即中獎順序；獎品管理顯示各獎項中獎名單與已抽進度、可逐一取消（重抽，名額重新計算、賓客回到抽獎池），大屏即時顯示中獎者；刪除獎項或活動時連帶刪除
- **`File`**：通用二進位檔案——內容直接以 `bytea` 存於資料庫，附原檔名、MIME 類型與位元組數（大小由資料庫 check 約束保證與內容長度一致，且不得為空檔）；本身不帶擁有者，由引用其 `ID` 的紀錄（如活動圖片、獎項圖片）決定讀取權限與刪除連動，建立檔案與寫入引用須在同一交易內完成
- **`GatheringImage`**：活動的一張圖片——指向 `File` 的位元組，以 `Type` 區分用途（封面／簽到頁背景／大屏背景，型別必填且不得為空字串，由資料庫 check 約束保證；新增用途只要加一個常數），`Position` 決定同用途多張圖片的顯示順序（同 `(gathering_id, type, position)` 查詢並依 `position, created_at` 排序）；刪除 `File` 連帶刪除圖片紀錄，刪除活動則連帶刪除圖片紀錄但不動 `File`，因此刪除活動的 handler 須自行一併刪除其圖片對應的 `File`

## 抽獎演算法

抽獎的核心是一句話：**每次按「抽出一位」都是在「當下的抽獎池」裡做一次均勻隨機取樣，再由後端寫下中獎紀錄**。大屏上滾動的名字只是動畫，結果在按下按鈕的那一刻就已由後端決定。實作集中在 [`internal/gatherings/draw.go`](internal/gatherings/draw.go)（抽出一位）與 [`internal/gatherings/draw_next.go`](internal/gatherings/draw_next.go)（隨機下一份）。

### 抽獎池：誰可以被抽到

`drawPool` 的條件（全部以該活動為範圍）：

1. `checkin_at IS NOT NULL` —— 已簽到（抽獎池就是現場到了的人）；
2. `id` 不在該活動任何中獎紀錄的 `guest_id` 之中 —— 一人最多中一次，另由資料庫唯一鍵 `(gathering_id, guest_id)` 兜底；
3. 獎項若設有**限定群組**，再限縮為該群組的成員（`gathering_guest_group_members`）。

池子排序為 `checkin_at ASC, name ASC`，只是為了讓渲染結果穩定（SSE 不會因為順序抖動而重複推送），與中獎機率無關。池子在**每一抽發生的當下**才讀取，因此抽獎中途才簽到的賓客，之後的每一抽都有機會；反之，抽完之後才到的賓客不會被補抽。

### 抽出一位（`drawOne`）

```text
交易開始 → 鎖住獎項列（SELECT … FOR UPDATE）
  已抽出筆數 >= 名額？        → 拒絕（full）
  群組抽獎但還沒選群組？      → 拒絕（group-unset）
  抽獎池為空？                → 拒絕（empty / group-empty）
  i = crypto/rand 均勻取 [0, len(pool)) → pool[i] 中獎
  寫入中獎紀錄（姓名、帳號快照）→ 群組抽獎清空 group_id → 提交
```

- **只有「正在抽獎」的獎項可抽**：大屏必須正在滾動該獎項，才可能有人從中出來，其餘狀態一律拒絕（`idle`）。
- **名額不另存**：剩餘名額永遠以「該獎項的中獎筆數」對 `Quantity` 即時計算；取消中獎（刪除紀錄）即釋放名額、該賓客回到池中，唯一鍵也隨紀錄刪除而釋放。
- **群組只用一輪**：群組抽獎（`DrawMethod = group`）抽出後在同一交易內把 `group_id` 清成 `NULL`，下一輪須重新選群組；普通獎項表單上設定的限定群組則是常駐限制，不會被抽掉。
- **機率**：`crypto/rand.Int(rand.Reader, big.NewInt(n))` 的回傳值在 `[0, n)` 上均勻分布（內部以拒絕取樣消除取模偏差），池中每位賓客機率完全相同（`1/n`），不因抽獎順序、簽到先後、群組大小或「最近有沒有抽到」而加權；抽過但被取消的賓客也一樣。

### 隨機下一份（`stageRandomPrize`）

抽獎控制頁的「隨機下一份」是**挑獎項**、不是挑人：

1. 候選 = 狀態為「等待」或「等待抽獎」、已抽出筆數 < 名額、且以其限定群組計算的抽獎池非空（抽了也沒人可中的獎項不列入）；
2. 在交易內先 `SELECT … FOR UPDATE` 鎖住活動列，讓「只有一個獎項在台上」的規則在鎖下成立；
3. 以 `crypto/rand` 在候選中均勻挑一個，寫入新的 `RandomToken`（16 bytes 的 hex nonce）並切成「正在抽獎」；
4. 原本在台上的獎項照手動切換的規則下台：名額已滿轉「已抽完」，否則回「等待抽獎」，並清除其 `RandomToken`。

`RandomToken` 是 nonce 而非布林旗標，所以同一個獎項被隨機抽中兩次，大屏會各演一次。大屏看到帶 nonce 的卡片才演挑獎動畫（獎項名稱先在還沒抽的獎項之間快轉，停下才落在抽中的那份）；手動切換的獎項照一般進場，不演這段。

### 為何用密碼學亂數、如何避免超發

- **不可預測**：獎項有價，抽獎不能像種子可推測的 `math/rand` 那樣被逆推，因此一律用 `crypto/rand`。
- **併發**：PostgreSQL 以 `SELECT … FOR UPDATE` 鎖列；SQLite 沒有該語法，改由 [`internal/database`](internal/database/database.go) 讓交易以 `BEGIN IMMEDIATE` 開始，一開場就拿寫鎖。兩者同樣把「讀池 → 寫中獎」序列化，兩個裝置同時按也只會有一邊成功抽出或上台。
- **邊界**：一次「抽出一位」只抽一位，不是一次抽滿名額（`Quantity` 為 10 就要按 10 次，中間取消會把人放回池）；「隨機下一份」只換台上的獎項，不動中獎紀錄；取消中獎（重抽）與刪除獎項／活動都連帶影響紀錄，但刪除賓客只解連、保留姓名與帳號快照，不會因此多出中獎名額。

## 專案結構

```
cmd/server/main.go            # 組裝 config、DB、handlers，啟動 HTTP server
frontend/                     # React 前端專案（React + TypeScript + Vite + Tailwind CSS，pnpm 管理）；dist/ 由 go:embed 內嵌
internal/config/              # .env 載入與環境變數驗證
internal/database/            # 依 DATABASE_DRIVER 開啟 PostgreSQL／SQLite 連線，統一兩者的約束違反錯誤判斷
internal/auth/                # OIDC 流程、callback 處理、帳號佈建
internal/gatherings/          # 活動、現場總覽、活動圖片、桌次、賓客、座位、禮物與獎品管理頁面（列表、建立、編輯、刪除，含抽出中獎與取消重抽），以及賓客自助簽到頁、簽到 QRCode 頁與大屏
internal/session/             # 登入 JWT 簽發與驗證（主辦方與賓客兩種權杖，HttpOnly cookie，主辦方另支援 Bearer header）
internal/model/               # GORM 資料模型（Account、OIDCIdentity、Gathering、Table、Guest、CheckinKey、Gift、Prize、Winner、GuestGroup、GuestGroupMember、File、GatheringImage）
internal/web/                 # 內嵌模板與 render helper
```

## 開發

```bash
go build ./...
go vet ./...
go test ./...
```

資料庫相關測試需要本機 PostgreSQL 上的 `gatherings_test` 資料庫，沒有時會自動 skip。套件測試以資料庫 advisory lock 序列化存取該資料庫，直接 `go test ./...` 平行執行亦安全。

改以 SQLite 跑同一套測試（每個測試使用各自的暫存資料庫檔案，不需要 PostgreSQL）：

```bash
TEST_DATABASE_DRIVER=sqlite go test ./...
```

local
KHbjb374MS5LE6DD