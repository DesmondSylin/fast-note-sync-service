# Debian 13 / Podman 部署

此工具採原生 amd64/arm64 建置、rootless Quadlet 與外部 PostgreSQL。原有 Docker 流程不變。首次使用在 Debian 測試機驗收後再部署正式環境。

## 操作順序

1. 管理員執行 `sudo bash setup-host.sh`，準備套件與 `fns` 帳號（重跑沿用）。確認 `/etc/subuid`、`/etc/subgid` 包含 fns，`podman info` 顯示 cgroup v2。
2. 以 `fns` 登入（例如 SSH；需有有效 user systemd session），在該帳號可讀的 checkout 執行後續指令。所有建置、部署都使用同一帳號。
3. `./init-postgres.sh`：輸入遠端 PostgreSQL 管理者連線資訊，建立專用 database/role。管理者需有 CREATEROLE、CREATEDB 與指定 owner 的權限。TLS 預設 require；需要 CA 驗證可選 verify-full 並按 libpq 標準配置憑證。
4. `./build.sh`：最後一行為映像名稱。編譯使用 go.mod 對應的 Go 1.26；主機不需 Go。
5. `./deploy.sh localhost/fast-note-sync:版本`：首次詢問對外 HTTPS URL；啟動後檢查狀態。
6. 既有反向代理指向 `http://127.0.0.1:9000`，須支援 WebSocket。以實際代理流量確認來源 IP，必要時在 `server.trusted-proxies` 設定精確來源，不設全網信任。Tunnel 由主機提供，不啟用服務內建 Tunnel。

資料預設在 fns 的 `$HOME/.local/share/fast-note-sync`；可在每次執行時一致指定 `FNS_HOME`。`FNS_PORT` 可調整 host port（預設 9000）。路徑不支援空白、引號、換行及 `%`。服務 CLI：`./service.sh start|stop|restart|status|logs`。

## 更新與重複部署

自行更新 checkout 後執行 build，再 deploy 新映像。build 使用 tracked 檔案的工作目錄內容（包含未提交修改），不包含未追蹤來源；請先 git add 需要納入的來源。勿在 tracked config/config.yaml 放入真實密碼，因為 Go 會 embed 此檔；正式設定只放外部部署目錄。

相同 image ID、設定與 Quadlet 且健康時不重啟。更新前停止服務，備份 config/storage，再切換映像。備份及舊映像不自動清除，管理員自行管理容量。設定不由新範本覆寫；新增必要欄位須在更新前人工比對該版本範本。`config/lastVersion` 一起保留。容器 root filesystem 唯讀，禁止在容器內以管理介面替換 binary；所有更新走映像部署。

首次初始化在 database.json 保存服務密碼（0600），以便失敗後重試。若目標同名 role 已存在但密碼不符，腳本停止；請指定全新專用名稱或由管理員核對既有帳密，不會重設密碼或接管資料庫。不要刪除部分完成初始化的 database.json 後盲目重跑。

## 失敗與復原

建置或部署前檢查失敗不停止舊服務。備份失敗會保留停止狀態。新版本啟動失敗會停止候選版本，不自動回退，因為啟動可能已修改資料庫。`service.sh logs` 可查看服務診斷。

外部 PostgreSQL 每日備份由管理員負責；須確認新建資料庫也納入備份範圍。部署檔案備份與每日 DB 備份不保證同一時間點。完整復原需先選定一致的 DB/檔案還原點；若已確認資料庫向下相容，才重新 deploy 舊 image ID。不得直接宣稱換回舊映像等於資料復原。

## 驗收

在獨立 Debian 13 / PostgreSQL：初始化及重跑、部分失敗重試、名稱/owner/權限衝突；首次與重複部署；停止後部署；新舊版本更新；重開機自啟；備份失敗、啟動失敗、並行部署；確認設定、密鑰、筆記、歷史、附件保持完整。透過真正代理測試登入、WebSocket 同步與附件上下載。健康端點之外，部署前另外執行 PostgreSQL SELECT 1。

不包含 registry、資料搬遷、零停機、資料庫備份排程、反向代理安裝或自動資料還原。
