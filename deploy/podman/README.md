# Debian 13 / Podman 部署

此工具採原生 amd64/arm64 建置、rootless Quadlet 與外部 PostgreSQL。原有 Docker 流程不變。首次使用在 Debian 測試機驗收後再部署正式環境。

## 操作順序

1. 管理員執行 `sudo bash setup-host.sh`，準備套件與 `fns` 帳號（重跑沿用）。確認 `/etc/subuid`、`/etc/subgid` 包含 fns，`podman info` 顯示 cgroup v2。
2. 以 `fns` 登入（例如 SSH；需有有效 user systemd session），在該帳號可讀的 checkout 執行後續指令。所有建置、部署都使用同一帳號。
3. `./init-postgres.sh`：首次先輸入持久化目錄的絕對路徑（例如 `/data/fast-note-sync`，沒有預設值），再輸入遠端 PostgreSQL 管理者連線資訊，建立專用 database/role。目錄必須由目前帳號可建立／寫入；需要管理員權限的父目錄請先建立並授權。管理者需有 CREATEROLE、CREATEDB 與指定 owner 的權限。TLS 預設 require；需要 CA 驗證可選 verify-full 並按 libpq 標準配置憑證。
4. `./build.sh`：最後一行為映像名稱。編譯使用 go.mod 對應的 Go 1.27；主機不需 Go。
5. `./deploy.sh localhost/fast-note-sync:版本`：首次詢問對外 HTTPS URL；啟動後檢查狀態。
6. 選擇既有反向代理或下方的內建 Cloudflare Tunnel。主機上的反向代理指向 `http://127.0.0.1:9000`（若指定 `FNS_PORT`，改用該 host port），須支援 WebSocket。以實際代理流量確認來源 IP，必要時在 `server.trusted-proxies` 設定精確來源，不設全網信任。

持久化位置由部署者輸入，不再預設資料目錄。選擇儲存於目前帳號的 `${XDG_CONFIG_HOME:-$HOME/.config}/fast-note-sync/deployment.json`（0600），後續初始化、部署及 Tunnel 設定自動沿用，不必每次指定環境變數。優先順序為明確指定的 `FNS_HOME` → 已儲存位置 → 互動詢問；環境變數僅覆寫當次操作，不改寫已儲存選擇。建置與服務管理不需要詢問資料目錄。

路徑須位於 checkout 外，不能是根目錄，也不支援空白、引號、換行、`%`、反斜線、`$` 或反引號。已儲存的目錄若消失，腳本停止，不自動建立空目錄代替。既有部署第一次使用新版腳本時，請輸入原資料目錄；選擇位置不會搬移資料。若需遷移，先停機、搬移資料、更新 Quadlet 掛載及此選擇檔，再啟動驗證。`FNS_PORT` 可調整 host port（預設 9000）。服務 CLI：`./service.sh start|stop|restart|status|logs`。

也可由自己的非 root 帳號執行建置與部署；該帳號須有可用的 rootless Podman、user systemd 及 linger。容器、映像與服務均屬於執行帳號，不會跨帳號共用。

僅使用內建 Tunnel 時，部署可指定 `FNS_PORT=none ./deploy.sh LOCAL_IMAGE`，完全不映射主機 port，健康檢查改在容器內執行。成功部署後會將選擇保存於外部資料目錄的 `host-port`，後續未指定 `FNS_PORT` 時沿用；明確指定數字可重新啟用映射。首次尚未保存時仍預設 9000。

## 設定自己的 Cloudflare Tunnel

以下網址均為範例；每位部署者使用自己的 Cloudflare 帳號、網域與 token。完成首次 deploy 後，以相同部署帳號在本目錄操作：

1. 在 Cloudflare 建立供這個服務使用的 Cloudflared Tunnel，取得 Tunnel token。與舊服務並存時建立獨立 Tunnel，不共用舊服務的 token。
2. 執行 `./configure-tunnel.sh`，沿用已儲存的資料目錄，輸入自己的 HTTPS 網址（例如 `https://notes.example.com`）及 Tunnel token。只貼 token，不貼整段安裝命令；token 隱藏輸入，不接受命令列參數。若初始化時僅以 `FNS_HOME` 覆寫位置，仍須指定同一個 `FNS_HOME`。
3. 執行 `./service.sh restart` 套用設定。腳本只儲存設定，不自行重啟；服務啟動時會下載並執行 cloudflared，需要對外網路。
4. 在該 Tunnel 新增 Published application 路由，Hostname 填自己的網域，Service 選 HTTP，URL 填 `127.0.0.1:9000`。內建 Tunnel 與服務位於同一容器，因此即使 host port 改為 9001，此處仍用 9000。同一 hostname 不要保留在舊 Tunnel 的路由中。
5. 確認 Tunnel 顯示 Healthy，以公開網址測試登入、WebSocket 同步與附件，再將自己的網址填入 Obsidian 外掛。

腳本僅修改外部 `config/config.yaml` 的 `server.ext-api-url` 與 `cloudflare` 設定，保留資料庫、密鑰等其他欄位；YAML 註解不保留。設定以 0600 原子替換，修改前在外部 `backups/` 保留 0600 的原始設定副本。備份也含 token／密碼，須同樣保密，不提交 Git、不放入映像或公開貼文。勿將 `FNS_HOME` 指向 checkout；專案內只保留範例資料。

重跑會重新詢問完整網址與 token，不顯示舊值；取消或輸入無效時不覆寫。輸入與既有設定相同則不改檔、不新增備份。腳本與 deploy 共用鎖，避免同時操作；不會呼叫 Cloudflare API 建立 Tunnel 或 DNS，也不會驗證 token 是否有效，須由實際啟動及公開網址驗收。

未來更新映像不需重建 Tunnel 或重跑此腳本，deploy 會保留外部設定。更換網域或 token 時重跑腳本、更新 Cloudflare 路由並重啟。若要停用內建 Tunnel，將外部設定的 `cloudflare.enabled` 改成 false、清空 token 後重啟，並自行處理 Cloudflare 路由。

## 反安裝

以原部署帳號執行 `./uninstall.sh`。腳本依 `FNS_HOME` 或已保存的目錄選擇定位資料；兩者都沒有時要求輸入原路徑，不會建立新的資料目錄。它會與部署共用鎖，核對 Quadlet、映像紀錄及容器掛載；發現同名資源不屬於這套部署時停止，不接管或刪除舊版服務。

執行前顯示帳號、服務／容器名稱及資料目錄，依序詢問：

1. 是否刪除整個持久化目錄，預設否。若選是，須再次輸入完整目錄路徑；其中的設定、筆記、附件、備份與密鑰都會刪除。拒絕刪除家目錄、checkout、工作目錄及含掛載點的目錄。
2. 是否移除目前部署使用的映像，預設否。其他容器仍使用時保留，不強制移除，也不清理其他版本或 build cache。
3. 輸入 `UNINSTALL` 才開始停止服務、移除 Quadlet、重新載入 user systemd 並移除容器。內建 Tunnel 程序隨容器停止。

預設保留資料、備份、映像及目錄選擇紀錄；可使用原資料與映像再次執行 deploy。選擇刪除資料時，也會移除指向該目錄的選擇紀錄。已不存在的資源可略過；錯誤會以非零狀態結束，輸出已完成及未完成項目，再次執行會重新檢查現況。

結束時（包含取消、失敗）會列出結果及未移除項目。以下資源一律不刪除：外部 PostgreSQL 資料庫／角色與紀錄、Cloudflare Tunnel／DNS／hostname 路由、Linux 帳號、linger、系統套件、checkout、其他服務與容器／網路／volume、其他映像版本、build cache、system journal，以及持久化目錄外的備份。Cloudflare 資源如不再使用，需自行至自己的帳號清理。保留的設定與備份仍含憑證，請勿公開。

## 更新與重複部署

在服務 repository 根目錄，以原部署帳號執行：

```bash
git pull --ff-only
./deploy/podman/build.sh
# 上一步成功後，複製最後一行輸出的完整映像名稱，取代下方佔位文字。
./deploy/podman/deploy.sh <建置最後輸出的映像名稱>
```

每一步成功後再執行下一步。更新原始碼前先確認工作目錄狀態；`git pull --ff-only` 若因分支分歧或本機修改失敗，先處理原因，不要直接繼續建置。上述命令須在 `fast-note-sync-service` repository 中執行，不是在工作區根 repository。

`build.sh` 自動產生 `localhost/fast-note-sync:<Git版本>-<建置時間>` 的映像名稱；工作目錄有變更時，Git 版本後會附加 `-dirty`。目前不提供自訂名稱參數。`deploy.sh` 的參數是選擇目前帳號的 Podman 中**已存在的映像名稱／tag 或 image ID**，不是替映像命名，也不會自動下載不存在的映像。若想使用自己的名稱，可先用 `podman tag <既有映像> <自訂名稱>` 加上 tag，再將該名稱交給 deploy；映像仍須符合本專案的容器啟動方式與設定範本格式，不能任意使用其他服務映像。

deploy 會解析映像的固定 image ID，重新產生目前帳號的 `~/.config/containers/systemd/fast-note-sync.container`，將 `Image=` 更新為該 ID，再重新載入 user systemd 並啟動服務。因此不必手改 Quadlet，也不會因日後同名 tag 指向其他映像就自行換版。容器名稱維持 `fast-note-sync`，systemd 服務名稱維持 `fast-note-sync.service`。

更新會沿用已保存的持久化目錄與 host port 選擇（包含 `none`）；既有資料庫設定、筆記、附件與 Tunnel token 不需重新輸入。部署切換時會短暫停止同步，備份設定及檔案後啟動新映像，並執行健康及資料庫連線檢查。失敗不會自動回退，因為新版本可能已執行資料庫遷移；復原限制見下方「失敗與復原」。

自行更新 checkout 後執行 build，再 deploy 新映像。build 使用 tracked 檔案的工作目錄內容（包含未提交修改），不包含未追蹤來源；請先 git add 需要納入的來源。勿在 tracked config/config.yaml 放入真實密碼，因為 Go 會 embed 此檔；正式設定只放外部部署目錄。

相同 image ID、設定與 Quadlet 且健康時不重啟。更新前停止服務，備份 config/storage，再切換映像。備份及舊映像不自動清除，管理員自行管理容量。設定不由新範本覆寫；新增必要欄位須在更新前人工比對該版本範本。`config/lastVersion` 一起保留。容器 root filesystem 唯讀，禁止在容器內以管理介面替換 binary；所有更新走映像部署。

部署腳本不執行 `podman rmi` 或 `podman image prune`，也不依數量或時間清除備份。確認新版本正常且不再需要舊版本後，才由管理員選擇清理舊映像與外部資料目錄下的 `backups/`；兩者須分別管理。可用 `podman images` 查看映像，以 `podman inspect --format '{{.Image}}' fast-note-sync` 確認目前使用的 image ID，再用 `podman rmi <確認不再需要的舊映像ID>` 移除指定映像，不使用強制刪除。保留舊映像本身不代表能安全還原資料庫。

每次初始化（包含重跑）都會重新詢問主機、端口、SSL 模式、資料庫、服務帳號、管理者帳號與密碼、maintenance database。已有連線設定作為預設，Enter 沿用；管理者密碼每次重新輸入、不保存。首次 SSL 預設 require，不使用 SSL 請明確輸入 disable。

初始化在 database.json 保存服務密碼（0600），以便失敗後重試。同一主機、端口及服務帳號會保留原密碼；修改目標主機、端口或服務帳號時產生新密碼，不修改遠端既有角色密碼。連線設定變更前保留 database.previous-*.json（0600）；輸入中途取消或格式無效不覆寫設定。已部署的 config/config.yaml 不會自動同步修改，部署後變更連線需另外更新服務設定。若目標同名 role 已存在但密碼不符，腳本停止；請指定全新專用名稱或由管理員核對既有帳密，不會重設密碼或接管資料庫。不要刪除部分完成初始化的 database.json 後盲目重跑。

## 失敗與復原

建置或部署前檢查失敗不停止舊服務。備份失敗會保留停止狀態。新版本啟動失敗會停止候選版本，不自動回退，因為啟動可能已修改資料庫。`service.sh logs` 可查看服務診斷。

外部 PostgreSQL 每日備份由管理員負責；須確認新建資料庫也納入備份範圍。部署檔案備份與每日 DB 備份不保證同一時間點。完整復原需先選定一致的 DB/檔案還原點；若已確認資料庫向下相容，才重新 deploy 舊 image ID。不得直接宣稱換回舊映像等於資料復原。

## 驗收

在獨立 Debian 13 / PostgreSQL：初始化及重跑、部分失敗重試、名稱/owner/權限衝突；首次與重複部署；停止後部署；新舊版本更新；重開機自啟；備份失敗、啟動失敗、並行部署；確認設定、密鑰、筆記、歷史、附件保持完整。透過真正代理測試登入、WebSocket 同步與附件上下載。健康端點之外，部署前另外執行 PostgreSQL SELECT 1。

不包含 registry、資料搬遷、零停機、資料庫備份排程、反向代理安裝或自動資料還原。

## PostgreSQL 與部署機同機

主機端 database.json 使用主機可連線的 IP／DNS。若 rootless 容器無法透過主機 LAN IP 連回 PostgreSQL，先用臨時容器確認 `host.containers.internal:5432` 可連線，再於首次 deploy 指定 `FNS_DB_CONTAINER_HOST=host.containers.internal`。此變數只作用於首次產生設定；既有設定需備份後明確修改 database 與 user-database 的 host。

容器設定使用 host.containers.internal 時，主機端 preflight 改以 database.json 的 host 檢查，仍使用服務設定中的端口、帳密、資料庫及 SSL 模式；不會將容器設定改回主機 IP。一般外部 PostgreSQL 保持原有位址。容器內實際連線仍須由服務啟動驗證。部署會顯示等待進度，服務提前退出時立即回報失敗。
