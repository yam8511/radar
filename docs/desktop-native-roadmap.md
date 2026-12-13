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

## 第二階段：即時性與詳情

- 改用 `/api/events/stream`（SSE）取代每 5 秒輪詢
- 資源詳情分頁：概要、關聯資源（owner / children / managers）、事件、YAML
- 依種類的概要畫面（Pod 容器狀態、Deployment rollout、Node 條件等），
  對照 `packages/k8s-ui` 的 renderers 逐一移植
- 自訂資源（CRD）瀏覽：由 `/api/api-resources` 動態產生側邊欄

## 第三階段：日誌與終端機

- Pod / 工作負載日誌串流（容器選擇、追蹤、搜尋、下載）
- exec 終端機（`/api/pods/{ns}/{name}/exec` WebSocket；評估 MyGo terminal 外掛）
- port-forward 管理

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
