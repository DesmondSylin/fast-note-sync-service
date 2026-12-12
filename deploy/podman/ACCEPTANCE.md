# 本機容器驗收：2026-12-12

環境：macOS 的 Podman 6.2.1，Podman machine Linux/arm64；PostgreSQL 17 隔離容器。未接觸正式資料庫或 Obsidian vault。

映像：`localhost/fns-acceptance:local`
Image ID：`9a703a55b777952856ea5be22ef56464674ee487317dea1d03ce761d51cc8dad`
服務版本：3.6.1；GitTag 測試標記 `local-acceptance`。來源包含當時 checkout 已追蹤檔案的未提交修改。

## 實跑通過

- 透過 configure.py context 產生建置輸入，以 Containerfile 完成 Linux/arm64 多階段建置。因 build.sh 限制 Linux 主機，本次直接呼叫 podman build，未宣稱 build.sh 全流程通過。
- 在 PostgreSQL 容器中執行原始 configure.py database，互動建立 database/role。查詢證實 owner 正確，服務 role 的 superuser/createdb/createrole 全為 false。
- 再次執行初始化成功，database.json 雜湊不變。
- 指向既有 postgres database 時拒絕 owner 衝突，原 owner 仍為 postgres。
- 產生 config，兩組 PostgreSQL 連線均執行 SELECT 1 成功。
- 服務以唯讀 root filesystem、可寫 config/storage volumes 啟動；HTTP health 回傳 healthy、版本 3.6.1。
- 真實 API 註冊、登入、建立 IsolatedAcceptance vault，資料庫存在 public.user 與 user_1 schema、vault 資料。
- 停止並刪除服務容器後，以同一映像與 volumes 重建；登入與 vault 查詢成功，storage marker 與 config/lastVersion 保留。
- 重建前後 config.yaml SHA-256 均為 `f27969fc81e6bb5fdc5a1e3c05bfa1d09906d4f1fdb1eed7f234506581ab6aef`。

## 未驗證

Debian 13 主機 setup-host.sh、非 root 實際帳號、build.sh/deploy.sh/service.sh 完整流程、Quadlet/systemd、重開機自啟、真正不同版本升級與失敗復原、TLS PostgreSQL、amd64、反向代理/Tunnel、Obsidian WebSocket 同步與附件傳輸。

本次是容器及 PostgreSQL 初始化 smoke，不是完整部署驗收。測試 PostgreSQL 明確選用 disable TLS，只限隔離容器網路；部署預設仍為 require。

測試容器、網路及資料 volumes 驗收後移除；建置映像保留。macOS /tmp 是 symlink，podman cp 使用 /private/tmp 避免路徑解析錯誤，此限制不代表 Debian 腳本失敗。
