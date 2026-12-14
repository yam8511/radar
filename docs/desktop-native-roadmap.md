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

## 第四階段（已完成）

詳情右上角的「Actions」選單依種類與狀態列出可做的操作；每個寫入都先檢視
再送出，並綁定使用者看到的版本：

- 編輯 YAML：轉成可編輯文字（補上 apiVersion／kind，移除 status、uid、
  resourceVersion 等伺服器欄位）→「Review changes」以伺服器 dry run 預覽，
  顯示接受與否、伺服器警告（例如 Helm 管理的物件）與預測結果對現況的差異
  →「Apply」帶 `reviewedContext` 與 `reviewedVersions`，檢視後叢集或物件
  變了就被拒絕；檢視後文字又改過則必須重新檢視。Secret 不提供編輯（值已遮蔽）
- 刪除：帶 uid／resourceVersion 前置條件；有 finalizer 時顯示等待中
- Deployment／StatefulSet／ReplicaSet 調整副本數；Deployment／StatefulSet／
  DaemonSet 重啟（帶 uid，被拒時說明原因，例如 rollout 已暫停）與回滾（選擇
  歷史版本）；Deployment 暫停／恢復 rollout
- Node cordon／uncordon；drain 先顯示 drain-plan 估算（逐一列出會驅逐、略過、
  可能被 PDB 擋下的 Pod 與原因），可調整 emptyDir／force 後再執行
- 寫入一律帶 `X-Radar-Connection`；409 `context_changed` 時重新讀取叢集狀態

### 第四階段未涵蓋（留待後續）

- GitOps 寫入警告（`/api/gitops/write-evidence`；目前只顯示伺服器 dry run 的警告）
- 容器沒有 shell 時改用 debug container
- Set image、批次操作、多文件 YAML 的新增（目前從物件的 YAML 編輯出發）

## 第五階段（已完成）

側欄最上方新增「Overview」群組，桌面版啟動後直接進入 Home：

- Home：叢集名稱與版本、Nodes／Pods／Deployments／Problems 四個數字卡（可點進
  對應清單；Problems 開啟只看問題的 Timeline）、CPU 與記憶體的使用量與 requests
  對容量、Pod 狀態環圈圖、Problems 與最近變更（點了開啟該物件）、各類工作負載數量。
  沒有權限或仍在載入而沒算進去的種類會明白寫出，不會顯示成 0
- Topology：Resources／Traffic 兩種模式，依命名空間分區、每區內以分層方式由左至右
  排列（減少交叉的重心排序），連線依關係著色，可縮放、以名稱標示，點物件開啟詳情。
  超過 1500 個物件或伺服器要求先選命名空間時，請使用者選命名空間
- Timeline：15 分鐘到 24 小時，每個物件一條泳道（有問題的排前面，最多 12 條），
  滑過標記看內容，下方列出所有事件，可只看問題、可搜尋，點一列開啟該物件
- Pod 與 Node 的 Overview 加上 CPU 與記憶體折線圖（Radar 從 metrics-server 收集的
  取樣），Pod 疊上 request 與 limit、Node 疊上 allocatable，可滑過看每個時間點
- 叢集有變動時，開著的頁面最多每 3 秒重新讀一次

### 第五階段未涵蓋（留待後續）

- 工作負載的 HTTP 速率、錯誤與延遲（需要 Prometheus 等來源，見 docs/workload-metrics.md）
- 拓樸圖的拖曳、收合群組、只看某物件的鄰近關係
- Timeline 的分組方式切換（依 owner／app）與 diff 檢視

## 第六階段（進行中）

已完成（側欄 Overview 群組新增三頁）：

- Helm：所有 releases 的列表（chart、版本、狀態、健康、revision），可搜尋。
  讀不到 Helm 紀錄的命名空間會說明，那些 release 改從部署出去的物件推得、
  狀態與 revision 標為未知。點一個 release 在原處打開：概覽與 notes、歷史、
  資源（點了開啟該物件）、values（可含 chart 預設值）與 manifest。
  由 k3s HelmChart 或 Flux 安裝的 release 會標明，且不提供任何寫入（會被蓋回去）；
  其餘可從歷史選一個 revision 確認後 rollback
- Helm 寫入（`helm_write.go`、`view_helm_write.go`）：
  - values 編輯：編輯使用者提供的 values，先渲染出 manifest 差異再套用，套用的就是預覽過的那份
  - upgrade：選版本（標出已安裝與最新、降版會提示），可順便改 values；一樣先看差異再套用。
    Radar 不知道 chart 從哪來時不給升級；若有已設定的來源發布同一個 chart 版本，
    可在對話框裡記錄它（伺服器會先比對套件與 Helm 存的 chart）。
    來源變更（需要預覽與 digest 綁定）、新增 repository 留在網頁版
  - uninstall：要打完整 release 名稱才能按
  - revision 比較：歷史頁「Compare revisions」或每列「Compare with current」，
    manifest、values（可含預設值）、資源（新增／移除／變更）三種檢視
  - 已在 kiri 用 prometheus-pushgateway 走完：改 values、記錄來源、3.11.0 → 3.11.2、比較、uninstall
- 稽核：三個類別的通過數與高／中風險數，依檢查分組（最嚴重的在前），
  展開看說明、修正方式與受影響的物件（點了開啟）；讀不到的輸入會說明
- 升級影響：預設下一個 minor 版本，可切到之後三個版本，結論、每項檢查的
  狀態與發現（受影響物件、證據、影響、修正方式），「Scan again」略過快取重掃。
  目標版本超出 Radar 規則涵蓋的範圍時會明說
- 每個檢查的發現先列 10 筆，其餘按「Show N more」展開

已完成：RBAC 檢視。ServiceAccount、Pod、Role／ClusterRole、Namespace 的詳情多了 Access 分頁：
帳號（或 Pod 執行用的帳號）直接與透過群組得到的 binding、各自授予的規則與彙整後能做的事，
高風險的權限（cluster-admin、跨叢集的萬用動詞或建立 Pod、提權動詞）以紅色警示，規則與網頁版相同，
只有資源萬用字元不算；Role 列出使用它的 binding 與對象；Namespace 列出其中的 binding。
讀不到 binding 時明說，不顯示部分結果。

已完成：Gitea Actions。伺服器新增 `/api/gitea/*`（只在本機、未開認證、loopback 的 Radar 提供），
桌面版：

- 「Gitea Actions」頁設定 Gitea 伺服器（網址、token 檔路徑、別名），儲存前先用 token 測連線；
  設定存在 `~/.radar/gitea.json`，只有路徑沒有 token
- workload 的 Overview 多了 Source 區塊：每個 container 的 repo 與 commit（點了用瀏覽器開到 Gitea），
  下面列出建出這個 commit 的 run（狀態、時間、連結），完成的 run 可以「Re-run」（先確認）；
  沒跑完的 run 每 4 秒重讀一次直到完成
- 測試環境：kiri 上的 `radar-gitea`（Gitea 28.4.0 + act_runner + 匿名 registry）與
  `admin/radar-gitea-test` repo

已完成：Velero 工作區（側欄「Backup & restore」，只在叢集有 Velero 時出現）：

- Overview：伺服器、排程、最新成功的排程備份、儲存位置一行看完，下面是 Needs attention
  （與網頁版同一套合併規則：伺服器停了只列一列並點名被它拖延的排程，被拒的 run 掛在
  不可用的儲存位置下），再來是排程表
- Schedules／Backups／Restores／Storage locations 四個清單；Backups、Restores 有 Failed 分段與搜尋
- Velero 物件的詳情 Overview 開頭是 Radar 對它的判讀與該做的事
- 動作：Back up now（綁定看過的版本，伺服器停了或備份控制器關閉時不給按）、
  Pause／Resume schedule（Resume 說明恢復後會發生什麼，可選擇跳過現在到期的那次）、
  Delete backup（透過 Velero 的 DeleteBackupRequest，要輸入名稱確認）；
  「Delete object」只刪物件並說明檔案還在、會被同步回來
- 尚未做：Coverage（沒有排程涵蓋的 namespace）、run 的錯誤訊息／Contents／Log／Volumes、
  排程的最近 10 次 run
- 測試資料：kiri 上的 `velero` namespace（`scripts/velero-demo` 的 fixtures，控制器縮到 0）

已完成：CNPG 工作區（側欄「Databases」，只在叢集有 CloudNativePG 時出現）：

- Clusters：每個 Cluster 一列，狀態徽章、Ready（operator 與 Pod 讀數不一致時兩者都說）、Primary、
  Replication（沒有 Prometheus 時明說 lag 不知道）、Backups、PG 版本與最嚴重的問題；
  排序與網頁版同一套（最嚴重的問題 → 緊急數 → 總數）。篩選：Needs attention 與四種保護姿態
  （無備份目的地、無 WAL 封存、單一實例、in-tree 備份），讀不完整時顯示 ≥N 或 –
- Backups／Schedules／Poolers 三個清單；讀不到的種類寫出原因，不當成 0
- Cluster 詳情 Overview 開頭是判讀：問題（同原因的失敗備份合成一列並點名每一個）與
  Instances、WAL 封存、最後一次備份、排程、目的地、可還原範圍、宣告物件、Pooler 等事實
- 動作（都經過 Radar 的 capabilities，送出時綁定看過的事實，有變就 409）：
  Back up now（選方法，預設非 deprecated 的）、Restart（列出重啟順序，要輸入名稱）、
  Reload configuration、Hibernate（列出會受影響的 Pooler 與排程，要輸入名稱）／Rehydrate；
  ScheduledBackup 的 Run now、Suspend／Resume schedule。operator 沒在 reconcile 時對話框會說
- 尚未做：Switchover、單一實例的重啟／fence／destroy、連線與鎖、還原、Pooler 動作、
  operator 狀態頁、報告下載

已完成：Capacity（側欄「Capacity」，唯讀；全叢集，不套 namespace 篩選）：

- Overview：NodePools／Nodes／NodeClaims／Pending pods 數字卡（讀不完整時是 ≥N，讀不到是 –，不當成 0）、
  排程容量（每種資源 requests 對 allocatable；還沒註冊的 claim 寫成「in flight」，
  超過整個叢集的待排需求寫在 // 之後，不畫進長條；長條沒有健康顏色）、
  Operational signals（可跳到 Demand、Activity 或 NodePool）、NodePool 清單、各管理者的節點群組
- 沒有 Karpenter 或沒有權限讀 NodePool 時只顯示叢集層級的部分，並說明原因；
  連 Node 都不能列時整頁說明被拒
- NodePool 頁：容量帳（limit、provisioned、headroom、allocatable、requests、in flight、
  unallocated、實際用量，每格標 = ≥ ≤ ?）、成員、機型組成、設定（requirements、taints、
  consolidation、disruption budgets）
- Demand：依狀態篩選的待排 pod 群組，選一組看每個 NodePool 的宣告相容性與理由
- Activity：依種類篩選的事件段落（「ended」和「failed」分開），選一段看證據，可載入更多
- 尚未做：Kueue 準入卡、NodePool 的節點／claim 成員清單、Activity 的時間窗與 NodePool 篩選、
  Demand 依 workload 篩選；Karpenter 部分只用假資料測過（測試叢集都沒有 Karpenter）

已完成：kagent 工作區（側欄「kagent」，只在叢集有 api.kagent.dev 時出現；套 namespace 篩選）：

- Overview：Agents（prepared／blocked／failed／processing）、Failing MCP servers、
  Models with credential problems、Attributed sessions 四張卡。sessions 來自 Agent Substrate，
  沒連上時寫「Unknown」並說原因，不當成 0；讀不完整的種類列出缺的權限，數字標 ≥
- Needs attention：與網頁版同一套分組與折疊（共用 Secret 的模型合成一組、同一原因被
  其他物件再報一次時折進領頭那筆，受影響的 Agent 旁註明效果），沒人用的項目收在
  「may be staged」底下
- Agents／MCP servers／Models 三個清單，有 All／Problems 分段與搜尋；Models 下面另列 ModelProviderConfig
- 點一列開該物件的頁面（只用 workspace 已讀到的資料）：Agent 的最新變更與新 session 跑的版本、
  模型、最新變更宣告的每個參照與狀態、要了卻沒提供的工具；MCP server 的探索狀態、提供的工具、
  header 來源與被哪些 Agent 用；Model 的憑證參照（只寫 Secret 與 key 名稱）與用途
- 尚未做：每個 Agent 的 session 分頁與 placement、對 workspace 讀不到的參照直接讀單一物件、
  WorkerPool 狀態、conditions 區塊；只用 `pkg/kagent` 的測試向量測過（測試叢集都沒有 kagent）

已完成：Agent Sandbox 工作區（側欄「Agent Sandbox」，只在叢集有 agents.x-k8s.io 時出現；套 namespace 篩選）：

- Needs attention：伺服器排好的順序，依嚴重度上色，前 8 筆其餘折疊（附各嚴重度筆數）；
  年齡依網頁版的上限規則（「up to 1d 18h」，控制器那筆是精確時間），標出也會出現在 Issues 的；
  每筆有 Radar 的解讀、下一步（指令另起一行可複製）、影響、相關物件與「not found／not read」、
  控制器或排程器的原文
- At a glance：Controller（讀不到時寫原因與缺的權限，不當成停了）、Sandboxes、Claims、
  Warm reserve，數字依讀取完整度標 ≥，整個種類讀不到時寫 Unknown；最近 7 天到期的列在下方
- Warm pools 分頁：狀態、ready/desired、template 與存在狀態、引用與已綁定的 claim 數；
  Sandboxes 與 Claims 連到既有的種類清單
- 讀不完整時頂端列出缺哪些種類與權限；全部讀完才寫「Nothing needs attention.」
- 尚未做：各物件的專屬頁（目前開的是通用的資源頁）；測試叢集都沒裝 Agent Sandbox，
  用 `pkg/agentsandbox` 的實測資料以 `Summarize` 組出 fixture 測過

已完成：Agent Substrate 工作區（側欄「Agent Substrate」，只在叢集有 ate.dev 時出現；namespace 篩選不適用，actor 屬於 atespace）：

- 頂端說明 Substrate API 的連線狀態（未設定、被拒、讀取失敗時寫原因，只剩 Kubernetes 的 WorkerPool）
  與各種類只讀到一部分的範圍（被拒或沒讀到的 atespace）
- Overview：Needs attention 依伺服器順序，前 6 筆其餘折疊；每筆有標題、時間下限（「at least 12m」）、
  解讀的第一句（全文在提示）、各群組、下一步與兩段指令（可複製）、主體與相關連結；
  底下寫幾個檢查有跑、哪些沒跑與原因、哪些面向沒有任何檢查。At a glance：Worker pools、
  Workers（沒 API 時改用 Kubernetes 的 Worker Pods）、Actor slots、Actors、Templates、
  Prometheus 的 Resumes／Crashes／Uploads，讀不到寫 Unknown 或 Not connected，部分讀取標 ≥；Atespaces 清單
- Actors：依需要處理排序，可切 Needs attention、依名稱過濾，連結帶來的篩選（state、template…）可清除；
  點一列開它所在的 worker Pod
- Workers：狀態、pool、node、actor 數／容量、Pod Ready 與 Terminating、狀態持續時間；點一列開 Pod
- Templates：golden snapshot 狀態（含「沒有 pool 能跑」）、actor 數與需處理數、符合的 pool、
  每個 actor 的 CPU／記憶體；點一列開該 template 的 actors
- 尚未做：Settings → Agent Substrate 連線設定（目前請到網頁版設定）、actor 與 template 的專屬頁
  （Snapshots、Logs、Egress、Spec）、WorkerPool 專屬頁；測試叢集都沒裝 Substrate，用依 wire 型別手寫的 fixture 測過

AI 調查與 MCP 設定（`ai.go`、`view_ai.go`）：

- 側邊欄「AI investigations」：偵測本機的 agent CLI（Claude Code、Codex、Cursor CLI、OpenCode），
  選 agent 與模式（Radar safeguards／My agent setup），「Check again」重新偵測；沒裝時說明要裝什麼
- 問一個問題開始調查（範圍跟著目前選的 namespace），或在任何物件頁按「Investigate with AI」調查那個物件
- 第一次用某個 agent 與模式時先顯示同意視窗（說明送出什麼、送到哪裡，My agent setup 另有警告），
  同意由伺服器記錄（`~/.radar`），與網頁版共用
- 調查頁即時顯示：agent 的文字與工具呼叫依時間順序交錯（「Reading logs for shop/api」這類說明）、
  結論卡（摘要、把握程度、未解決的問題、下一步、排除的假設、可展開的完整報告）；可追問、可停止；
  串流中斷時從最後一個事件編號接續
- 調查紀錄：清單、開啟舊的調查會重播整段、清除已完成的紀錄。紀錄存在磁碟，與 Wails 版相同
  （`aiHistory` 設定，預設開）
- MCP 視窗：端點位址與各 AI 工具的設定（Claude Code、Codex、Cursor、VS Code、Copilot CLI、
  OpenCode、Claude Desktop、Gemini CLI、Zed），工具清單直接向程序內的 MCP 端點 `tools/list`
  取得並標出寫入工具；「Keep port」把目前的 port 存進設定檔，之後啟動沿用（被占用時改用別的，視窗會說明）
- 不做：Apply（讓 agent 修改叢集）與修改後的驗證、證據卡與引用、原本的 Issue 對照，請用網頁版
- 已用 google@leda-on-prem 驗證（唯讀）：偵測到 Claude Code、重播既有的調查、MCP 視窗列出 38 個工具。
  沒有在實機上發起新的調查（會用使用者的 agent 帳號並記錄同意），那一段由測試涵蓋

尚未做：

- GitOps（Argo CD / Flux）

## 第七階段：桌面版功能對齊

已完成：應用程式選單、關於視窗、單一實例（`cmd/desktop-native/menu.go`）：

- 選單列：File（Refresh、Close、Quit）、Edit（系統編輯角色）、View（Home、Topology、Timeline、
  全螢幕）、Window、Help（文件、GitHub、About）。macOS 的 About 與 Quit 在應用程式選單裡，
  File 與 Help 就不再重複。Refresh 在 macOS 是 Cmd+R，其他平台是 Ctrl+Shift+R：選單快捷鍵會
  先於焦點元素收到按鍵，Ctrl+R 是終端機的反向搜尋
- About：Radar、版本、標語、平台、radarhq.io（MyGo 的標準關於面板；Windows 是訊息方塊）
- 單一實例：第二次啟動在載入 kubeconfig、啟動伺服器之前就把參數交給執行中的那一份並結束，
  執行中的視窗會還原並帶到前面。MyGo 的鎖會等到前一份完全結束（含更新後重啟）
- 修正：結束時伺服器回傳 `net.ErrClosed` 被當成錯誤而 `os.Exit(1)`，把關閉流程砍到一半
- 已在 kiri 用 automation 驗收：第二份 0 秒交接結束、About 內容、View → Topology、
  File → Refresh、File → Exit 結束碼 0

自動更新的程式已接上（MyGo 的 `plugins/updater/native`，原生 UI 的更新視窗）：

- 啟動 10 秒後與每天在背景檢查；有新版時視窗顯示版本說明，可安裝、稍後提醒或略過此版，
  下載後重新啟動進新版
- 選單「Check for Updates…」：macOS 在應用程式選單的 About 之後，其他平台在 Help 裡
- 與 Wails 版同一個開關：設定檔 `noVersionCheck` 或 `RADAR_DISABLE_VERSION_CHECK` 關掉背景檢查，
  手動檢查仍可用（也讓伺服器的版本檢查跟著這個設定）
- 沒有設定更新金鑰的建置不會檢查，手動檢查時視窗說明原因（已實機看過：「Development builds do not
  update themselves.」）

登入 shell 的環境（`internal/loginenv`，從 `cmd/desktop/env.go` 搬出來，兩個桌面版共用）：

- 啟動時、載入 kubeconfig 之前，從 Finder、Dock 或桌面捷徑開的 app 向使用者的登入 shell（`-l -i`）
  取 PATH、KUBECONFIG、AWS/GCP/Azure 設定與 Hub 覆寫，exec 認證外掛（gke-gcloud-auth-plugin、aws）
  和 agent CLI 才找得到；再補上常見的工具資料夾（Homebrew、`~/.local/bin`、krew…）
- Windows 沒有登入 shell，只補常見資料夾；已實機確認啟動正常。macOS、Linux 的行為由搬過來的測試涵蓋

旗標與設定檔（`internal/desktopcfg`，兩個桌面版共用）：

- 與 Wails 版相同的全部旗標，預設值一樣來自 `~/.radar/config.json`：kubeconfig 與 namespace（含
  `--namespaces`）、timeline 儲存（memory/sqlite/postgres、保留期限、大小上限）、Prometheus、OpenCost 幣別與
  Kubecost 設定、MCP 模式（`--no-mcp`、`--mcp-read-only`、exec/http 工具）、`--disable-exec`、
  `--disable-helm-write`、`--disable-auto-port-forward`、`--pod-shell-default`、`--no-version-check`、pprof
- namespace 清單超過檢查上限時，跟 Wails 版一樣說明要改哪個設定並擋住叢集存取；也會照設定忘記上次的
  context、監看自訂關聯規則檔
- 視窗依每個 namespace 的 `/api/capabilities`（與網頁版相同的合併規則）隱藏不允許的操作：不能 exec 就沒有
  Terminal 分頁，不能寫 Helm 就沒有 Upgrade、Uninstall、values 編輯與 rollback。切換 context 或重新連線時重問
- 已實機確認：`--disable-exec` 時 Pod 沒有 Terminal 分頁；`--timeline-storage=sqlite` 寫到指定的 `--timeline-db`

尚未做：

- 自動更新的發布設定：用 `mygo keygen` 產生簽章金鑰（私鑰放 CI secret，不進 repo），
  `mygo.json` 加 `updates.publicKey` 與發布位置（`github` 加上自己的 `tagPrefix`，例如 `desktop-native-v`，
  避免跟 CLI 的 release 混在一起；或 `url`），發布時 `mygo build -upload` 上傳到草稿 release。
  要用哪個 repo、誰保管金鑰、何時發布，等維護者決定
- 簽章（Windows 憑證、macOS signingIdentity 與公證）與安裝程式；`mygo.json`、圖示與 `make desktop-native-package` 已完成
- 決定是否以原生版取代 Wails 版

## 跨階段事項

- i18n（MyGo catalog；lobe-mygo 已內建英文與簡中）
- 鍵盤操作與無障礙
- 縮小執行檔（`mygo build` 正式版約 135MB，主要是內含的整個 Radar 伺服器）
- 每階段以 `ui.NewTester` 測試，並用 automation 外掛在真實叢集驗收
