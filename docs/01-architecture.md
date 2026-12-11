# 系统总体架构与低占用工程设计

本文档定义 `UsageSC` 的总体系统拓扑、规划的 Monorepo 目录结构、Tauri v2 与 Go 核心引擎之间的进程生命周期及 IPC 握手协议、闲置低占用内存预算控制，以及完整 CLI 与本地 HTTP API 契约。

---

## 1. 系统总体拓扑

`UsageSC` 采用 **本地单引擎 + 极薄桌面壳** 的跨平台低占用架构（支持 Tauri 桌面端与 Linux/WSL 无头 CLI/Daemon）：

```mermaid
flowchart LR
    subgraph LocalSources["Local AI Tool Logs (Read-Only)"]
        CC["Claude Code JSONL"]
        CX["Codex CLI JSONL"]
        GM["Gemini CLI JSON / JSONL"]
        OC["OpenCode SQLite WAL"]
        AG["Antigravity JSONL"]
        MM["MiniMax Code JSONL / SQLite"]
        IDE["IDE Plugins: Cline / Roo / Cursor / Copilot"]
    end

    subgraph GoCore["Go Core Engine (usagesc binary / Sidecar)"]
        COL["60s Incremental Collectors"]
        DB[("SQLite WAL\nmodernc.org/sqlite")]
        PRC["Pricing & 5h Window & Budget"]
        SYNC["Sync Engine & E2EE"]
        API["Local HTTP API + CLI"]
        COL --> DB
        DB --> PRC
        PRC --> API
        DB <--> SYNC
    end

    subgraph DesktopShell["Tauri v2 Shell (Rust)"]
        TRAY["System Tray + Native Notify"]
        KEY["OS Keychain & Autostart"]
        WV["Lazy Vue 3 WebView\n(Destroy on Close)"]
    end

    subgraph RemoteSync["Serverless Sync Targets"]
        DAV["WebDAV\n(Jianguoyun / Nextcloud / Alist)"]
        GIT["GitHub / Gitea Private Repo"]
    end

    LocalSources --> COL
    API <-->|"127.0.0.1 + Bearer Token"| TRAY
    API <-->|"127.0.0.1 + Bearer Token"| WV
    KEY -->|"Inject Secrets"| GoCore
    SYNC <-->|"HTTPS Devices Shards"| DAV
    SYNC <-->|"REST / Git Data API"| GIT
```

### 核心职责切分

| 组件 | 运行载体 | 核心职责 | 禁忌与边界 |
| :--- | :--- | :--- | :--- |
| **Go 核心引擎 (`usagesc`)** | 单一静态二进制（`CGO_ENABLED=0`） | 60 秒增量扫描、SQLite 持久化、定价与 5h 窗口计算、预算评估、WebDAV/Git 同步、E2EE 加解密、CLI 输出、本地 REST/SSE 服务 | 不依赖系统 GUI 库；能在无头 Linux/WSL 服务器独立运行。 |
| **Tauri v2 壳 (`src-tauri`)** | 原生 Rust 进程 | 托管 Go Sidecar 生命周期、系统托盘菜单与实时摘要文本、按需创建/销毁主窗口 WebView、OS 原生弹窗通知、OS Keychain 凭据存取、开机自启 | 不直接解析 AI 日志文件，不操作业务 SQLite，不驻留后台隐藏 WebView。 |
| **Vue 3 前端 (`apps/web`)** | Tauri 桌面 WebView（开发期支持 Demo 预览） | 严格基于 Vercel 设计系统的图表看板、会话排查、分享卡片图渲染、设置与双语 i18n | 通过 `DataAdapter` 隔离本地 Go HTTP API（`LocalGoAdapter`）与离线示例数据（`DemoAdapter`），不直接解析日志或直连远端存储。 |

---

## 2. Monorepo 目录结构

当前 Phase 1–3 已落地 `core/`、`apps/web/`、`apps/desktop/` 与 `scripts/`，Phase 4 将在此基础上补全 `core/internal/crypto/` 与 `core/internal/sync/`：

```text
unianx-usagesc-system/
├── README.md
├── docs/                              # 设计规格文档
├── core/                              # Go 核心引擎（独立 Go Module）
│   ├── go.mod
│   ├── cmd/usagesc/main.go            # CLI 入口（daemon / stats / daily / statusline 等）
│   └── internal/
│       ├── api/                       # 本地 HTTP/SSE 服务、Host/Bearer 鉴权中间件
│       ├── collector/                 # 10 个本地 AI 工具采集器 + 通用 ~est 估算器
│       │   ├── antigravity/
│       │   ├── claudecode/
│       │   ├── codex/
│       │   ├── gemini/
│       │   ├── minimaxcode/
│       │   ├── opencode/
│       │   └── ide/                   # cline, roocode, cursor, copilot
│       ├── config/                    # 配置加载、路径解析、环境变量覆盖
│       ├── crypto/                    # [Phase 4] PBKDF2-SHA256 + AES-256-GCM 二进制信封
│       ├── pricing/                   # 内嵌定价快照、LiteLLM/models.dev 更新器、汇率/倍率
│       ├── store/                     # SQLite DDL 迁移、查询聚合、5h 窗口、预算检查
│       └── sync/                      # [Phase 4] SyncStorage 接口、WebDAV、GitHub、Gitea 适配器
├── apps/
│   ├── web/                           # Vue 3 + TS + Vite + Tailwind CSS v4（Tauri 桌面端 UI）
│   │   ├── package.json
│   │   └── src/
│   │       ├── adapters/              # LocalGoAdapter & DemoAdapter
│   │       ├── components/            # Geist 基础组件、自定义 SVG 图表、分享卡片渲染器
│   │       ├── i18n/                  # zh-CN / en-US 字典
│   │       ├── views/                 # Overview / Sessions / Models & Devices / Settings
│   │       └── styles/                # design.md & design.dark.md CSS Tokens
│   └── desktop/                       # Tauri v2 桌面端外壳
│       ├── package.json
│       └── src-tauri/
│           ├── Cargo.toml
│           ├── tauri.conf.json
│           ├── binaries/              # 构建阶段拷贝的 usagesc-<target-triple> Sidecar
│           └── src/                   # tray.rs, sidecar.rs, window.rs, keychain.rs, notify.rs
└── scripts/                           # Sidecar 交叉编译、图标生成脚本
```

---

## 3. Tauri ↔ Go 进程生命周期与 IPC 协议

### 3.1 启动与端口/密钥握手

桌面端启动时，Tauri Rust 层优先检查用户是否已配置「复用系统独立守护进程」；默认使用内嵌 Sidecar 模式，流程如下：

1. **拉起子进程**：Tauri 启动 `usagesc daemon --managed --port 0 --stdin-watchdog`。
   - `--port 0`：由操作系统分配 `127.0.0.1` 上的随机空闲 TCP 端口，彻底规避固定端口冲突。
   - `--managed`：开启管理模式，Go 进程自动生成 32 字节随机十六进制 Bearer Token（仅存在于内存与握手管道，不落盘）。
2. **Stdout 首行 JSON 握手**：Go 引擎完成 SQLite 迁移与端口监听后，向 `stdout` 输出单行 JSON 并立即 flush：
   ```json
   {
     "status": "ready",
     "pid": 24108,
     "port": 54321,
     "token": "8f9c2d...",
     "version": "0.1.0",
     "data_dir": "C:\\Users\\...\\AppData\\Roaming\\usagesc"
   }
   ```
3. **健康检查与本地安全隔离**：
   - Tauri 解析到握手 JSON 后保存 `(port, token)` 到 Rust `AppState`。
   - Go HTTP 服务仅监听 `127.0.0.1`，并挂载双层安全中间件：
     - **Host 白名单校验**：仅允许 `127.0.0.1:<port>` 与 `localhost:<port>`，防御 DNS Rebinding 攻击。
     - **Token 鉴权校验**：所有 `/api/v1/*` 请求必须携带 `Authorization: Bearer <token>`（SSE 连接支持在 Tauri 内置通道或 `Sec-WebSocket-Protocol`/query 传一次性 short-lived 票据，优先用 `fetch` 流或自定义 header）。
4. **前端获取连接参数**：当用户点击托盘打开主窗口时，Tauri 创建 WebView，前端通过 Tauri `invoke('get_engine_connection')` 拿到 `{ baseUrl, token }` 并注入 `LocalGoAdapter`。

### 3.2 孤儿进程防呆（Stdin Watchdog）

Windows/Linux/macOS 上若 Tauri 主进程被任务管理器强杀，Sidecar 容易变为孤儿进程长期占锁。`--stdin-watchdog` 机制如下：

- Tauri 持有 Go Sidecar 的 `stdin` 写入句柄且保持开启（不发送任何业务数据）。
- Go 端启动一个极轻的阻塞读取 goroutine 监听 `os.Stdin.Read(...)`。
- 一旦 Tauri 正常退出或意外崩溃，操作系统内核立即关闭管道写端，Go 侧读到 `io.EOF`，在 500 ms 内完成 SQLite `PRAGMA wal_checkpoint(TRUNCATE)` 并优雅退出。

### 3.3 原生系统能力桥接

Go 引擎本身不链接 GUI/Keychain 原生 C 库，需要桌面交互时采用「状态事件流」反向通知 Rust 层：

- Go 触发预算预警或同步错误时，向 SSE `/api/v1/events/stream` 推送 `budget_alert` / `sync_error` / `tray_dirty` 事件；
- Rust 托盘常驻协程订阅该事件流，收到 `budget_alert` 时直接调用 Tauri Notification Plugin 弹出原生系统通知；
- 同步凭据（WebDAV 密码、GitHub PAT、E2EE 口令）在桌面模式下由 Rust 通过 `keyring` crate 存入系统凭据库，并在启动/更新设置时通过本地 `POST /api/v1/secrets/hydrate` 注入 Go 内存（仅驻留内存，不写入明文配置文件）。

---

## 4. 极致低占用预算与调优方案

为达成**桌面端日常后台闲置总 RSS 控制在 20–35 MB**的目标，工程上执行以下硬性约束：

### 4.1 内存预算拆分表

| 进程 / 模块 | 闲置目标 RSS | 打开主窗口期间 | 关键控制手段 |
| :--- | :--- | :--- | :--- |
| **Tauri Rust 主进程** | 8–12 MB | 12–18 MB | 仅保留托盘图标、轻量 Tokio 任务与 reqwest/hyper 短连接，无重型前端状态缓存。 |
| **Go 核心引擎 (`usagesc`)** | 12–20 MB | 15–28 MB | 设置 `GOMEMLIMIT=24MiB` 与 `GOGC=50`；SQLite 连接池上限 `MaxOpenConns(2)`；`PRAGMA cache_size = -2000`（上限 2 MB 页缓存）。 |
| **WebView 渲染进程** | **0 MB（已销毁）** | 70–130 MB | **关闭即销毁策略**：监听窗口 `CloseRequested` 事件执行 `window.destroy()`，彻底卸载 WebView2 / WKWebView / WebKitGTK 子进程。 |
| **闲置合计** | **20–32 MB** | 97–176 MB | 不使用 Electron；图表全部为手写 SVG，无 ECharts/Chart.js 等大体积库。 |

### 4.2 零句柄占用与低 CPU 调度策略

按照已确认决策，后台采用**定时增量轮询**代替长期递归目录监听器（`fsnotify`）：

1. **采集轮询周期（默认 60 秒）**：
   - 遍历已知数据目录（单次目录枚举在常规机器上约 20–200 个文件）；
   - 先比对文件 `mtime_ns` 与 `file_size`，未变化的文件**零 I/O 直接跳过**；
   - JSONL 文件依据 `scan_checkpoints.byte_offset` 直接 `Seek` 到上次读取末尾只读新增行；
   - 单次无变更轮询耗时 `< 3 ms`，CPU 占用接近 `0.0%`，且绝不持有日志目录句柄（避免 Windows 上占用或阻塞 AI 工具清理工作区）。
2. **即时刷新**：
   - 用户打开主窗口、点击托盘菜单「刷新」、或运行任意 `usagesc` CLI 查询命令时，立即触发一次同步增量扫描（防抖合并 1 秒内重复触发），保证数据永远最新。
3. **远端批量同步周期（默认 15 分钟）**：
   - 仅当本地数据库存在 `dirty_months`（过去 15 分钟内有新增/变更记录）或到达远端 Pull 检查点时才发起网络请求；无变更时静默跳过，避免无意义网络唤醒与 Git 提交污染。

### 4.3 系统托盘实时摘要与 macOS 菜单栏浮窗

- **macOS**：点击菜单栏图标在图标正下方按需创建轻量 Vue WebView 浮窗（`312 × 276`，无边框圆角卡片，对齐 Vercel 设计系统，展示今日费用/Token/缓存命中率、活跃 5h 窗口进度与倒计时、同步状态以及「打开看板 / 立即同步 / 设置 / 退出」快捷操作）；失焦、`Esc` 或再次点击图标时立即销毁 WebView 释放内存，闲置期保持 0 MB WebView 占用。右键菜单保留精简原生操作（`Open Dashboard`、`Sync Now`、`Launch at Startup`、`Quit UsageSC`）。关闭主窗口时保持后台驻留，点击程序坞图标通过 `RunEvent::Reopen` 重新唤起主窗口。
- **Windows / Linux**：系统托盘保持纯原生菜单渲染（不挂载隐藏 HTML 托盘弹窗），左键点击托盘图标打开/聚焦主看板窗口，右键菜单结构如下：

```text
UsageSC · 今日 $3.42 / 1.84M tokens
────────────────────────────────────
5h 窗口: 420K tokens (剩余 2h 14m)
同步: 已同步 · 4 分钟前 (GitHub)
────────────────────────────────────
打开看板 (Open Dashboard)
立即扫描并同步 (Sync Now)
────────────────────────────────────
开机自启 [✓]
退出 UsageSC
```

Rust 层每 60 秒（或收到 SSE `tray_dirty` 推送时）请求 `/api/v1/tray-summary` 更新菜单/提示文本，单次 payload `< 300 bytes`。

---

## 5. CLI 命令规范

`usagesc` 作为单一 Go 二进制，在 Windows / macOS / Linux / WSL 无头服务器上可直接通过终端运行，与桌面端共享同一份 `~/.config/usagesc` 或 OS 标准配置/数据目录。

### 5.1 核心子命令清单

| 命令 | 说明 | 常用参数 |
| :--- | :--- | :--- |
| `usagesc daemon` | 启动后台采集与同步守护进程（无头 Linux/WSL 可配合 `systemd --user` 常驻） | `--port`, `--managed`, `--stdin-watchdog`, `--poll-interval 60s` |
| `usagesc stats` | 展示综合概览（今日 / 本周 / 本月 Token、费用、缓存命中率、5h 窗口） | `--device`, `--tool`, `--currency USD\|CNY`, `--no-est`, `--json` |
| `usagesc daily` | 按天列表展示近期消耗与模型明细 | `--days 14`, `--from`, `--to`, `--tool`, `--json` |
| `usagesc sessions` | 按会话列出消耗排行，排查异常高耗对话与缓存命中率 | `--limit 20`, `--sort cost\|tokens\|time`, `--tool`, `--json` |
| `usagesc window` | 查看当前与近期 5 小时滚动窗口消耗、速率（burn rate）及重置倒计时 | `--hours 5`, `--tool claudecode`, `--json` |
| `usagesc sync` | 立即执行远端 Push/Pull 同步 | `--push-only`, `--pull-only`, `--dry-run`, `--verbose` |
| `usagesc statusline` | 单行极简状态输出，供 Starship / tmux / Claude Code 状态栏嵌入（读取本地增量扫描缓存，毫秒级返回） | `--format claude\|tmux\|plain\|json`, `--currency` |
| `usagesc pricing update` | 从开源定价库更新本地模型价格快照并展示变更模型 | `--source litellm\|modelsdev`, `--dry-run` |
| `usagesc doctor` | 诊断各 AI 工具日志路径探测结果、OpenCode WAL 可读性、同步连通性与 E2EE 密钥状态 | `--json` |
| `usagesc config` | 查看或修改基础配置（如开启某工具估算、设置设备名称、切换币种） | `get`, `set`, `list` |

### 5.2 `usagesc statusline` 输出样例

```bash
# Claude Code / Starship 单行嵌入（含今日消耗 + 当前 5h 窗口 + 缓存命中率）
$ usagesc statusline --format claude
⚡ Today $3.42 (1.84M) · 5h: 420K (2h14m left) · Cache 81%

# tmux 右侧状态栏精简输出
$ usagesc statusline --format tmux
AI $3.42 | 5h:420K
```

---

## 6. 本地 HTTP API 契约（v1）

所有本地接口统一挂载于 `http://127.0.0.1:<port>/api/v1`，响应头固定 `Content-Type: application/json`，错误统一返回 `{ "error": { "code": "...", "message": "..." } }`。

| 方法与路径 | 用途 | 核心查询/请求参数与返回要点 |
| :--- | :--- | :--- |
| `GET /api/v1/health` | 健康检查（免鉴权仅返回状态） | `{ "ok": true, "version": "0.1.0", "uptime_sec": 120 }` |
| `GET /api/v1/tray-summary` | 托盘摘要 | 今日 Token、今日费用、当前 5h 窗口汇总、最近同步时间与状态 |
| `GET /api/v1/overview` | 看板 KPI 总览 | `?from=&to=&device=&tool=&include_est=true&currency=USD`；返回总费用、总 Token 分项、缓存命中率、估算占比、与上一周期环比 |
| `GET /api/v1/timeseries` | 趋势柱状/面积图序列 | `?granularity=hour\|day\|week\|month&group_by=tool\|model\|device`；返回时间桶数组 |
| `GET /api/v1/heatmap` | 年度贡献热力图 | `?year=2026&device=&tool=`；返回全年 365/366 天每日聚合矩阵与分位数阈值 |
| `GET /api/v1/sessions` | 会话明细分页列表 | `?page=&limit=&sort=&tool=&device=&search=`；返回聚合后的会话清单 |
| `GET /api/v1/sessions/{sessionHash}` | 单会话剖析详情 | 返回该会话内按模型/时间拆分的事件流（已脱敏，无 Prompt） |
| `GET /api/v1/window` | 滑动窗口分析 | `?window_hours=5&tool=`；返回当前活跃块消耗、速率、重置倒计时与历史块对比 |
| `GET /api/v1/devices` | 多设备列表 | 本机与同步拉取到的所有设备元数据与最后活跃时间 |
| `GET /api/v1/collectors/status` | 采集器探测状态 | 各本地采集器扫描路径、发现文件数、最后扫描耗时、估算开关状态 |
| `PUT /api/v1/collectors/{tool}` | 更新采集器开关 | 启用/禁用工具、调整自定义扫描路径、独立开关 `allow_estimation` |
| `GET /api/v1/pricing` / `POST /api/v1/pricing/update` / `PUT /api/v1/pricing/overrides` | 定价查询、在线更新与倍率覆写 | 支持按 `(tool, model)` 配置单价覆写与倍率（如 `0.2` 倍中转、CNY 汇率） |
| `GET /api/v1/budgets` / `PUT /api/v1/budgets` | 日/月预算规则与告警记录 | 费用/Token 阈值、预警比例（80%/100%）、启用状态 |
| `POST /api/v1/sync/trigger` | 立即触发扫描或同步 | `{ "scan": true, "push": true, "pull": true }` |
| `GET /api/v1/sync/config` / `PUT /api/v1/sync/config` | 同步渠道与 E2EE 配置 | 配置 WebDAV / GitHub / Gitea、同步周期与 E2EE 启用状态 |
| `POST /api/v1/secrets/hydrate` | 运行期注入凭据（仅 Tauri 调用） | 将 OS Keychain 读取的远端 Token 与 E2EE 口令写入 Go 进程内存 |
| `GET /api/v1/events/stream` | SSE 实时事件推送 | 推送 `scan_completed`、`sync_state`、`budget_alert`、`tray_dirty` |
