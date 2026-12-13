# 原生桌面版（MyGo）後續階段

`cmd/desktop-native` 用 MyGo 原生 UI（`github.com/egoist/mygo/ui`）搭配
lobe-mygo 元件繪製視窗，資料透過同一行程內的伺服器 handler 讀取既有的
`/api` 路由（`internal/nativeui/api.go`）。網頁 UI 與 Wails 桌面版
（`cmd/desktop`）不受影響。

建置：`make desktop-native`；打包：`make desktop-native-package`（設定在 `cmd/desktop-native/mygo.json`）；要用 `mygo-automation` 操作時用
`make desktop-native-e2e`，並以 `MYGO_AUTOMATION=<socket 路徑>` 啟動。

## 第一階段（已完成）

- 側邊導覽（工作負載、網路、設定、儲存、叢集五個區塊）
- context 切換、namespace 篩選、重新整理
- 資源列表：排序、欄寬調整、名稱篩選、狀態 Tag、CRD printer columns、
  部分覆蓋（partial coverage）警告
- 資源詳情：唯讀 YAML（Secret 值遮蔽）、複製
- 連線狀態列

## 第二階段（已完成）

- 即時更新：同一行程內訂閱 `/api/events/stream`（SSE），變更每 0.5 秒合併
  一次後只重新讀取受影響的列表、詳情與事件；串流斷線以 1～30 秒退避重連，
  另保留 30 秒的慢速輪詢當後備（漏掉通知只會變成延遲）。狀態列顯示目前是
  「Live updates」還是「Refreshing every 30s」
- 資源詳情分頁：概要、關聯資源、事件、YAML
  - 概要：Pod（容器狀態／重啟／映像）、Deployment／StatefulSet／DaemonSet／
    ReplicaSet、Service（ports）、Node（容量／可分配、taints）、ConfigMap／
    Secret（只列 key，不顯示值）、Job、CronJob、PVC、Ingress（規則）、Event，
    所有種類都有 metadata 與 conditions（依條件極性上色）
  - 關聯資源：來自 REST 讀取的 `relationships`，可點擊跳到該物件（並切換
    列表到該種類）；只知道名字、無權讀取的參照標示「no access」
  - 事件：依 involvedObject 比對（有 UID 時以 UID 為準），新到舊
- CRD 瀏覽：由 `/api/api-resources` 動態產生側邊欄（每個 API group 一個區塊，
  預設收合），列表帶 `group` 參數

### 第二階段未涵蓋（留待後續）

- 概要尚未移植：HPA、NetworkPolicy、PV、StorageClass、CRD 專屬畫面
  （Argo CD、Flux、cert-manager 等 integrations 的 renderers）
- 列表與詳情的即時更新是「收到通知就重新讀取」，尚未就地套用 diff

## 第三階段（已完成）

- 日誌分頁（Pod，以及 Deployment／StatefulSet／DaemonSet／ReplicaSet／Job
  透過其 Pod）：串流 `/logs/stream`（SSE），先取最後 500 行再持續追蹤；
  批次寫入唯讀編輯器、自動換行、最多保留 10000 行。可選容器、前一次執行
  （Previous）、時間戳記、追蹤（Follow）、搜尋、停止／重新串流、另存檔案；
  工作負載的每行標示 `[pod/container]`
- 終端機分頁（Pod）：MyGo terminal 外掛（libghostty-vt）接上
  `/api/pods/{ns}/{name}/exec` WebSocket，支援縮放、切換容器、重新連線；
  帶 Pod UID，Pod 被重建時伺服器會拒絕。容器沒有 shell 等錯誤直接顯示在
  終端機內
- 連接埠分頁（Pod、Service）：列出宣告的連接埠，一鍵 port-forward 到
  127.0.0.1 的空閒連接埠、開啟網址、停止；UDP 不提供（Kubernetes 只轉送
  TCP）。狀態列顯示目前的轉送數量
- 寫入類請求（port-forward、exec）都帶 `X-Radar-Connection`，叢集切換後
  不會送到另一個叢集（409 `context_changed`）

### 第三階段的注意事項

- `go build`（`make desktop-native`）產生的執行檔第一次開終端機時，會從
  MyGo 的 GitHub release 下載 libghostty-vt 到使用者快取（檢查 SHA-256）；
  `mygo build`（`make desktop-native-package`）會把它打包進 App，不需下載
- 尚未做：容器沒有 shell 時改用 debug container（那是寫入操作，留給第四階段）、
  exec 的 shell 選擇（bash／sh）、跨物件的 port-forward 總覽面板

## 第四階段：寫入操作

- 編輯並套用 YAML（`/api/resources/apply`、server dry-run 預覽、diff viewer）
- 刪除（含 uid / resourceVersion 前置條件）、scale、restart、rollback、
  pause / resume、cordon / drain
- GitOps 寫入警告（`/api/gitops/write-evidence`）
- 所有寫入要處理 409 `context_changed` 與 503 `cluster_unavailable`

## 第五階段：視覺化

- 拓樸圖（traffic / resources 兩種模式），需用 MyGo 繪圖 API 自製
- 事件時間軸
- 指標圖表（MyGo `ui/chart`：CPU、記憶體、HTTP 速率與延遲）
- Home 總覽（容量、工作負載、Issues）

## 第六階段：整合與工作區

- Helm releases（列表、revisions、rollback）
- GitOps（Argo CD / Flux）
- 稽核、升級影響分析、RBAC 檢視
- 各整合工作區（CNPG、Velero、Karpenter 容量、kagent 等）
- AI 診斷 / MCP 設定

## 第七階段：桌面版功能對齊

- 應用程式選單、關於視窗、單一實例
- 自動更新（MyGo updater 外掛）
- macOS 從登入 shell 補 PATH（gcloud、aws 等認證外掛）
- 與 `cmd/desktop` 相同的完整旗標與設定檔支援（timeline 儲存、Prometheus、
  成本、MCP 模式等）
- 簽章（Windows 憑證、macOS signingIdentity 與公證）與安裝程式；`mygo.json`、圖示與 `make desktop-native-package` 已完成
- 決定是否以原生版取代 Wails 版

## 跨階段事項

- i18n（MyGo catalog；lobe-mygo 已內建英文與簡中）
- 鍵盤操作與無障礙
- 縮小執行檔（`mygo build` 正式版約 135MB，主要是內含的整個 Radar 伺服器）
- 每階段以 `ui.NewTester` 測試，並用 automation 外掛在真實叢集驗收
