# 管理员配置接口文档 (`/api/admin/config`)

本文档描述了管理员用于获取和更新系统配置的 API 接口。配置参数同步自 `config/config.yaml`。

---

## 1. 概述

该接口允许具有管理员权限的用户查看和修改系统的核心配置。配置修改后会持久化到服务器的配置文件中，大多数设置即时生效；少数设置（目前为 `noteHistoryKeepVersions`）**需要重启服务后才生效**，更新响应会通过 `restartRequired` 标示（见 3.1）。

- **基础路径**: `/api/admin/config`
- **认证方式**: 需要 `Authorization` 请求头传递 `Token`。
- **权限要求**: 仅限管理员（`AdminUID` 匹配的用户）访问。如果 `adminUid` 设置为 `0`，则默认不限制管理员访问权限（慎用）。

---

## 2. 获取配置 (`GET`)

获取当前的系统配置信息。

### 请求头
| 参数名          | 类型     | 是否必选 | 说明                 |
|:----------------|:---------|:---------|:---------------------|
| `Authorization` | `string` | 是       | 用户登录令牌 (Token) |

### 响应示例
**状态码**: `200 OK`

```json
{
  "code": 1,
  "status": true,
  "message": "成功",
  "data": {
    "fontSet": "local",
    "registerIsEnable": true,
    "fileChunkSize": "512KB",
    "softDeleteRetentionTime": "90d",
    "uploadSessionTimeout": "1d",
    "adminUid": 0,
    "historyKeepVersions": 100,
    "noteHistoryKeepVersions": 300,
    "noteHistoryKeepVersionsSource": "inherited",
    "pipelineWindowUp": 8,
    "pipelineWindowDown": 4
  }
}
```

> `noteHistoryKeepVersions` 与 `noteHistoryKeepVersionsSource`（只读）反映**设置文件解析后的有效值**，也就是下次重启会套用的值，不一定等于服务当前执行中的政策。`noteHistoryKeepVersionsSource` 为 `explicit` 表示设置文件明确设置了 `app.note-history-keep-versions`；为 `inherited` 表示未设置，沿用 `app.history-keep-versions`（两者都未设置时为 `100`）。

---

## 3. 更新配置 (`POST`)

更新系统配置信息。

### 请求头
| 参数名          | 类型     | 是否必选 | 说明                 |
|:----------------|:---------|:---------|:---------------------|
| `Authorization` | `string` | 是       | 用户登录令牌 (Token) |
| `Content-Type`  | `string` | 是       | `application/json`   |

### 请求参数 (JSON)
| 参数名                    | 类型      | 示例值    | 说明               |
|:--------------------------|:----------|:----------|:-------------------|
| `fontSet`                 | `string`  | `"local"` | 界面字体设置       |
| `registerIsEnable`        | `boolean` | `true`    | 是否开启用户注册   |
| `fileChunkSize`           | `string`  | `"1MB"`   | 文件同步分块大小   |
| `softDeleteRetentionTime` | `string`  | `"30d"`   | 软删除笔记保留时长 |
| `uploadSessionTimeout`    | `string`  | `"24h"`   | 上传会话过期时间   |
| `adminUid`                | `integer` | `1`       | 管理员 UID         |
| `noteHistoryKeepVersions` | `integer` | `0`       | 笔记历史保留策略（**需重启生效**）：`0` 为无限保留，其他值须 ≥ `100` |
| `pipelineWindowUp`        | `integer` | `8`       | 上行同步流水线窗口大小（在途批次数） |
| `pipelineWindowDown`      | `integer` | `4`       | 下行同步流水线窗口大小（在途页数）   |

### 3.1 更新响应

更新成功时，`data` 会带回提交的参数；设置了 `noteHistoryKeepVersions` 时，另外包含：

| 字段               | 类型       | 说明                                                                                                                                                                                                                       |
|:-------------------|:-----------|:---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `restartRequired`  | `string[]` | 需要重启服务后才生效的设置键，目前只会是 `["noteHistoryKeepVersions"]`。未设置该字段时不出现。                                                                                                                              |
| `retentionImpacts` | `string[]` | 新值相较**服务目前执行中的政策**，生效后可能被永久删除的数据类别；没有影响时不出现。<br>• `note_history_versions`：超出最新 N 笔且早于回收桶保留期的笔记版本。<br>• `recycle_bin_items`：过期的回收桶笔记（连同历史）与附件；只在从无限改为有限、且 `softDeleteRetentionTime` 有效时出现。<br>放宽保留（改为 `0` 或调高 N）不会列出任何影响。 |

```json
{
  "code": 1,
  "status": true,
  "data": {
    "noteHistoryKeepVersions": 300,
    "restartRequired": ["noteHistoryKeepVersions"],
    "retentionImpacts": ["note_history_versions", "recycle_bin_items"]
  }
}
```

---

## 4. 参数详情与默认值

| 字段                      | 类型      | 默认值    | 详细描述                                                                                                                                       |
|:--------------------------|:----------|:----------|:-----------------------------------------------------------------------------------------------------------------------------------------------|
| `fontSet`                 | `string`  | `"local"` | **字体设置**：<br>• 留空：不设置特定字体。<br>• `local`：使用系统本地字体。<br>• 字体链接：从网络加载特定字体。                                       |
| `registerIsEnable`        | `boolean` | `true`    | **注册开关**：控制是否允许新用户注册。若关闭，注册 API 将返回错误。                                                                                |
| `fileChunkSize`           | `string`  | `"512KB"` | **分块大小**：文件上传和下载时的分块大小。支持单位：`B`, `KB`, `MB`, `GB`（如 `1MB`, `1024`）。`0` 表示默认 512KB。                                   |
| `softDeleteRetentionTime` | `string`  | `"90d"`   | **软删除保留时长**：笔记删除后进入回收站的保留时间（如 `30d`, `12h`）。超过此时间将被物理删除。建议设置足够长以确保离线设备同步。`0` 表示不自动清理。 |
| `uploadSessionTimeout`    | `string`  | `"1d"`    | **上传会话超时**：文件分块上传会话的有效期（如 `5m`, `1d`）。`0` 表示永不超时。                                                                     |
| `historyKeepVersions`     | `integer` | `100`     | **系统文件历程保留版本数**：只作用于 Obsidian 系统文件历程。`0` 表示无限保留。未设置 `noteHistoryKeepVersions` 时，笔记历史也沿用此值。                                                                  |
| `noteHistoryKeepVersions` | `integer` | 沿用 `historyKeepVersions` | **笔记历史保留策略**（**需重启生效**，保存后服务仍以启动时的值运行）：<br>• `0`：无限保留。不依数量或时间清理任何版本；回收桶中的笔记与附件也不会被自动清理（Obsidian 设置的回收桶与删除墓碑仍依 `softDeleteRetentionTime` 清除）。<br>• `N`（须 ≥ `100`）：最多保留 N 笔，是宽松上限——新增版本后超过 N 笔时删除最旧的 1 笔；定期清理只删除超出最新 N 笔、且早于 `softDeleteRetentionTime` 的版本。<br>• 小于 `100` 的正数与负数会被拒绝（业务码 `505`），设置文件不变。<br>• 未设置时沿用 `historyKeepVersions`，保存其他设置时不会把该键写入设置文件；显式设置 `0` 会写入 `note-history-keep-versions: 0`。 |
| `adminUid`                | `integer` | `0`       | **管理员 UID**：指定特定的用户 UID 作为管理员。`0` 表示不启用特定的管理员权限校验逻辑（建议在初始化后设置为实际的管理员 UID）。                     |
| `pipelineWindowUp`        | `integer` | `8`       | **上行同步流水线窗口大小**（3.6.0+）：pv≥2 连接上行分批同步允许同时在途未确认的批次数，读取处钳制到 `[0,32]`。`0` 表示禁用窗口、退回逐批 stop-and-wait（**运行时回滚开关**：出问题时改为 `0` 即可立即生效，无需重启或降级版本）。字段类型为可空整型，仅当请求体显式携带该字段时才会更新，可正确区分"未传"与"显式传 `0`"。 |
| `pipelineWindowDown`      | `integer` | `4`       | **下行同步流水线窗口大小**（3.6.0+）：pv≥2 连接下行分页同步允许服务端同时预推的在途页数，读取处钳制到 `[0,16]`。`0` 表示禁用窗口、退回逐页 stop-and-wait，同为运行时回滚开关；字段语义与 `pipelineWindowUp` 一致。 |

---

## 5. 常见错误

| 状态码 | 业务代码 (code) | 说明                                                              |
|:-------|:----------------|:------------------------------------------------------------------|
| `401`  | `508`           | 登录状态失效，请重新登录。                                          |
| `200`  | `445`           | **此操作需要管理员权限**：当前登录 UID 与配置的 `adminUid` 不匹配。 |
| `200`  | `505`           | **参数验证失败**：请求数据格式不正确，或时间/容量格式无法解析。      |
