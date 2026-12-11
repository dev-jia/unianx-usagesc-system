# 实施路线图、环境配置与验收标准

本文档记录本地开发环境准备清单、`UsageSC` 四个实施阶段（Phase 1–4）的明确交付边界，以及关键的非功能性性能与安全验收红线。

---

## 1. 开发环境前置检查与配置

### 1.1 当前工作机环境探针结果

在编写本规格文档时对当前 Windows 开发环境执行了工具链检查，现状如下：

| 工具 | 要求版本 | 当前 `PATH` 检测结果 | 备注 |
| :--- | :--- | :--- | :--- |
| **Node.js** | `>= 22.x` | **已就绪** (`v22.21.0`) | 可直接启动前端工程原型 |
| **pnpm** | `>= 9.x` | 未检测到 | 可通过随 Node 附带的 Corepack 一键启用 |
| **Go** | `>= 1.24` | 未检测到 | Phase 1 编码前需安装或加入 `PATH` |
| **Rust / Cargo** | `stable` | 未检测到 | Phase 3 Tauri 桌面集成前需安装 |

### 1.2 Windows 快速环境补齐指引

进入编码阶段前，按需补齐缺失工具链（推荐 PowerShell）：

```powershell
# 1. 启用 pnpm（利用已安装的 Node v22）
corepack enable
corepack prepare pnpm@latest --activate

# 2. 安装 Go（或从 https://go.dev/dl/ 下载 MSI）
winget install GoLang.Go

# 3. 安装 Rust（Phase 3 Tauri 桌面构建时需要；需确保已安装 Visual Studio C++ Build Tools 与 WebView2）
winget install Rustlang.Rustup
```

验证全部就绪：

```powershell
node -v; pnpm -v; go version; rustc --version; cargo --version
```

---

## 2. 四阶段实施路线图

采用 **「先核心数据引擎、再视觉看板、再极薄桌面集成、最后同步与加密」** 的稳健演进路径，确保每个阶段结束都可独立运行与验证。

### Phase 1：Go 核心引擎 + 本地采集器 + CLI（可独立跑在终端与 WSL）

**交付目标**：初始化 `core/`，打造零 CGO、高可靠的数据采集、定价与 CLI 报表核心。

- [x] 初始化 Go Module（`modernc.org/sqlite` + WAL 配置 + Schema v1 自动迁移）。
- [x] 实现本地采集器及脱敏管道：
  - `claudecode`（流式 `message.id:requestId` 去重、断点续读）
  - `codex`（区分 `last_token_usage` 与 `total_token_usage` 增量）
  - `gemini`（单文件重写 `mtime/size` 触发幂等 upsert，支持 JSONL）
  - `opencode`（SQLite WAL 只读打开与锁冲突快照兜底）
  - `antigravity`（扫描 `transcript.jsonl`，排除 `transcript_full.jsonl`）
  - `minimaxcode`（JSONL + SQLite WAL 双源扫描并按 `msg_id` 去重）
  - `ide`（Cline / Roo Code 精确解析；Cursor / Copilot Chat 精确优先 + 可选 `char_heuristic_v1` 估算并标 `is_estimated=1`）
- [x] 构建单一本地 `<data_dir>/pricing.json`（仅 LiteLLM，冷启动自动校验后整体原子替换）+ 内置兜底快照 + 自定义倍率/币种（USD/CNY）。
- [x] 实现 5 小时滚动窗口切分器与预算阈值检查器。
- [x] 实现本地 HTTP API v1（含 `127.0.0.1` + Bearer Token + Host 校验）与 `daemon --managed --port 0 --stdin-watchdog`。
- [x] 实现完整 CLI 子命令：`stats` / `daily` / `sessions` / `window` / `statusline`（含 `--period`） / `pricing update` / `doctor` / `config`。
- [x] **阶段验证**：使用各工具的脱敏模拟 Fixture 跑通单元测试与边界用例（半行 JSONL、流式重复块、OpenCode/MiniMax 并发锁、估算开关）。

---

### Phase 2：Vue 3 Vercel 风格看板 + 分享卡片 + i18n（先验视觉与交互）

**交付目标**：初始化 `apps/web/`，完整还原 `vercel.com/design.md` 与 `design.dark.md`，通过 `LocalGoAdapter` 对接 Phase 1 引擎。

- [x] 搭建 Vue 3 + TypeScript + Vite + Tailwind CSS v4 工程，内嵌 `Geist Sans` / `Geist Mono` 字体子集与 Light/Dark Token 表。
- [x] 实现无 Logo 极简顶栏（右侧 4 枚线性图标）、`760px` 窄边距响应式布局、双语 i18n（跟随系统默认中/英）与主题切换。
- [x] 手写轻量 SVG 图表组件：`TrendBarChart`、52 周单色灰度 `ContributionHeatmap`、`BreakdownBar`。
- [x] 完成 4 个核心视图：`Overview`（主次分层 KPI）、`Sessions`（行内手风琴剖析）、`Models & Devices`、`Settings`（全宽单列分组）。
- [x] 实现 **Vercel 风格分享卡片图**（`1200×630` 横版 / `1080×1350` 竖版 SVG 预览 + 2x Offscreen Canvas PNG 导出）。
- [x] **阶段验证**：通过 `vue-tsc`、`vitest` 与 Vite 构建（首屏核心 JS gzip `61.97 KB <= 120 KB`），并在 Go `httptest` 验证全套 HTTP API v1 读写契约（含 CORS、`sessions?device=`、`collectors`、`pricing/overrides`、`budgets`、`sync`）及 `daemon` 就绪握手。

---

### Phase 3：Tauri v2 低占用桌面端集成

**交付目标**：初始化 `apps/desktop/`，封装极薄 Rust 壳，实现托盘常驻、关窗释放内存与系统原生能力。

- [x] 配置 Tauri v2 工程与 `externalBin` Sidecar 构建脚本（[build-sidecar.mjs](../scripts/build-sidecar.mjs) 自动按目标三元组打包 `CGO_ENABLED=0` Go 二进制）。
- [x] 实现 Sidecar 启动与 stdout JSON 握手协议、stdin 管道防孤儿监控（`--stdin-watchdog`）。
- [x] 实现原生系统托盘菜单（展示今日 Token/费用、5h 窗口、同步状态）与 60s 定时 / SSE 文本刷新。
- [x] 严格实现 **关闭主窗口即 `window.destroy()` 销毁 WebView**（`RunEvent::ExitRequested` 保持托盘常驻），托盘点击秒级重建窗口。
- [x] 集成系统原生通知（订阅 SSE `budget_alert` / `sync_error`）、OS Keychain 凭据托管（`keyring`）与开机自启（`tauri-plugin-autostart`）。
- [x] **阶段验证**：通过 `cargo test`（含真实 Go Sidecar 握手与 stdin EOF 优雅退出集成测试）及 `cargo build --release` Windows 静态链接编译（实际桌面交互与 RSS 驻留内存需本机启动 `usagesc` 窗口开关实测）。

---

### Phase 4：无服务端多端同步 + E2EE

**交付目标**：打通多台桌面端与无头 CLI 之间的跨设备零冲突同步与可选端到端加密闭环。

- [x] 实现按设备分片目录导出/导入器（`devices/<device_id>/meta.json`、`index.json`、`shards/*.jsonl.gz`）。
- [x] 实现 **WebDAV** 适配器（坚果云限流退避 / Nextcloud / Alist）与 **GitHub / Gitea** 私有仓库适配器（Git Data API 单 Commit 批量提交）。
- [x] 实现 `USAGSC01` E2EE 二进制信封（`PBKDF2-SHA256` 600k + `AES-256-GCM`）、`meta.json` 的 `key_check` 快速校验、AAD 防篡改验证与明文↔密文历史重加密切换。
- [x] 打通 Go `/api/v1/sync/*`（含 `/sync/status`、`/sync/test`、`/sync/trigger`）、`/api/v1/secrets/hydrate`、15 分钟后台自动同步、CLI `usagesc sync`（`--push`/`--pull`/`--scan-only`/`--dry-run`/`--test`/`--force`）与桌面端「设置 -> 同步与 E2EE」及 OS Keychain 凭据持久化闭环。
- [x] **阶段验证**：两台设备互相 Push/Pull 并发无冲突测试、WebDAV 限流重试与 GitHub/Gitea 单 Commit 提交验证、E2EE 开启/关闭/改密及错口令即时拦截测试全部通过。

---

## 3. 量化验收与性能红线

在发布或日常自用验收时，所有指标须满足以下基准线：

| 验收维度 | 量化指标 / 硬性要求 |
| :--- | :--- |
| **桌面闲置常驻内存** | 关闭主窗口后，Tauri Rust + Go Daemon 总 RSS **≤ 35 MB**（目标 20–32 MB）。 |
| **本地扫描性能** | 60 秒无变更增量轮询耗时 **≤ 5 ms**；常规 50 个日志文件的增量更新 **≤ 20 ms**；不持有目录长期文件锁句柄。 |
| **CLI 启动响应** | `usagesc statusline` 冷启动到退出总耗时 **≤ 50 ms**。 |
| **桌面前端首屏体积** | `apps/web` 生产构建核心 JS（gzip 后）**≤ 120 KB**，无大型图表第三方库。 |
| **数据去重与准确性** | 重复运行全量扫描 10 次，`usage_events` 记录数与总费用 **0 漂移**；所有估算数据均正确标记 `is_estimated = 1` 且支持一键剔除查看。 |
| **隐私安全** | 任意远端分片（明文或密文）与分享卡片图中 **0 条** Prompt 原文、**0 条** 本机绝对路径。 |
| **E2EE 加解密一致性与安全性** | 跨平台 Go 客户端（Win / macOS / Linux）加解密 100% 互通；41 字节头部作为 GCM AAD 校验防篡改；口令错误时在校验 `meta.json` 的 `key_check` 阶段即立即拦截报错。 |
