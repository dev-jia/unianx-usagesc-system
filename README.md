# UsageSC

> 跨平台、极低占用、无服务端多端同步的个人 AI 用量统计工具。

`UsageSC` 专注于**零入侵解析本机 AI 编程工具日志**，在不接入任何云端 API Key 或账单账号的前提下，统一统计 Token 消耗、缓存命中效率、5 小时滚动窗口及等效费用，并通过 **WebDAV** 或 **GitHub / Gitea 私有仓库** 实现个人多设备间的安全同步。

> **当前项目状态**：**Phase 1（Go 核心引擎 + 本地采集器 + CLI）**、**Phase 2（Vue 3 桌面看板 + 分享卡片 + i18n）** 与 **Phase 3（Tauri v2 桌面壳 + 托盘 + Sidecar + OS Keychain）** 已实现并通过构建测试；**Phase 4（WebDAV / GitHub / Gitea 同步 + E2EE）** 待开发。

---

## 核心特性

- **纯本地零入侵采集**：默认只读取本机 CLI 与 IDE 插件日志，已覆盖 10 类数据源：
  - **Claude Code**（`~/.claude/projects/**/*.jsonl`）
  - **OpenAI Codex CLI**（`~/.codex/sessions/**/rollout-*.jsonl`）
  - **Gemini CLI**（`~/.gemini/tmp/**/*.json` / `*.jsonl`）
  - **OpenCode**（`opencode.db` SQLite WAL + 历史 JSON）
  - **Antigravity**（`~/.gemini/antigravity/brain/**/transcript.jsonl`）
  - **MiniMax Code**（`~/.minimax/v2/sessions/**/*.jsonl` + `runtime-state.sqlite`）
  - **IDE / 编辑器插件**：Cline、Roo Code、Cursor、GitHub Copilot Chat
- **精确与估算分离**：凡包含真实 `usage` 的日志按实统计；部分缺乏精确字段的 IDE 插件支持按工具独立开启本地估算，并在界面明确标注 `~est`。
- **极低常驻内存（目标 20–35 MB）**：
  - **Tauri v2（Rust）** 仅负责系统托盘、Sidecar 守护生命周期、原生通知与 OS Keychain；**关闭主窗口即彻底销毁 WebView 进程**。
  - **Go 核心引擎** 采用无 CGO 的纯 Go SQLite（`modernc.org/sqlite`）与断点增量轮询（默认 60 秒轮询，不长期占用文件句柄），可作为独立 CLI / 守护进程运行在 Windows / macOS / Linux / WSL 无头环境。
- **无服务端零冲突同步 + 可选 E2EE**：
  - 放弃自建后端，基于按设备分片目录 `devices/<device_id>/...` 实现天生零写冲突同步。
  - 首发支持 **WebDAV**（坚果云 / Nextcloud / Alist）与 **GitHub / Gitea 私有仓库**（REST API 单 Commit 批量提交）。
  - 仅同步脱敏后的事件级元数据（绝不含 Prompt 原文与绝对路径），支持开启基于 `PBKDF2-SHA256 + AES-256-GCM` 的纯 Go 端到端加密。
- **Vercel Geist 视觉系统**：
  - 严格参考 `vercel.com/design.md` 与 `vercel.com/design.dark.md` 打造黑白灰工程风明暗双主题界面。
  - 桌面端界面基于 **Vue 3 + TypeScript + Vite + Tailwind CSS v4** 构建，支持中英双语与 **Vercel 风格用量分享卡片图（PNG / SVG）**。
- **终端友好**：提供 `usagesc stats` / `daily` / `sessions` / `window` / `sync` / `statusline` 等 CLI 命令，轻松接入 Starship、tmux 或 Claude Code 状态栏。

---

## 技术栈总览

| 层级 | 选型 | 说明 |
| :--- | :--- | :--- |
| 桌面外壳与托盘 | **Tauri v2 (Rust)** | 系统托盘实时摘要、关窗销毁 WebView、原生通知、OS 凭据库 |
| 本地核心引擎与 CLI | **Go 1.24+ (`CGO_ENABLED=0`)** | 采集器、SQLite 存储、定价与窗口计算、Sync Engine、E2EE、HTTP API |
| 本地数据库 | **SQLite (`modernc.org/sqlite`)** | WAL 模式 + 断点续读表 + 多维复合索引 |
| 桌面端前端界面 | **Vue 3 + TS + Vite + Tailwind CSS v4** | Geist Sans / SF Mono、自定义轻量 SVG 图表、中英双语 i18n |
| 同步与加密 | **WebDAV / GitHub / Gitea + AES-256-GCM** | 设备分片目录布局、可选端到端加密（`PBKDF2-SHA256`） |

---

## 设计规格文档导航

| 文档 | 内容摘要 |
| :--- | :--- |
| [docs/README.md](./docs/README.md) | 文档总目录、12 项架构决策记录（ADR）汇总表与审阅核对清单 |
| [docs/01-architecture.md](./docs/01-architecture.md) | 总体架构拓扑、Monorepo 结构、Tauri ↔ Go Sidecar IPC、低占用预算与 CLI/API 契约 |
| [docs/02-data-and-collectors.md](./docs/02-data-and-collectors.md) | SQLite DDL、本地采集器解析与防踩坑规范、隐私脱敏、定价引擎与 5h 窗口/预算告警 |
| [docs/03-sync-and-security.md](./docs/03-sync-and-security.md) | 按设备分片零冲突协议、WebDAV / GitHub / Gitea 适配器、E2EE 二进制信封与凭据安全存储 |
| [docs/04-ui-design-system.md](./docs/04-ui-design-system.md) | Vercel Light/Dark CSS Token、反模式约束、视图 IA、分享卡片图与 Vue 3 桌面前端架构 |
| [docs/05-roadmap.md](./docs/05-roadmap.md) | 工具链前置检查、Phase 1–4 实施路线图与量化性能/安全验收红线 |

---

## 下载与安装

预编译桌面端安装包发布在 [GitHub Releases](https://github.com/dev-jia/unianx-usagesc-system/releases)，当前提供 Windows（x64 `.exe`）、macOS（Apple Silicon `arm64` `.dmg`）与 Linux（x64 `.AppImage` / `.deb`）。

### macOS（Apple Silicon）首次运行放行

1. 下载 `*_aarch64.dmg`，打开后将 `UsageSC.app` 拖入「应用程序」（`/Applications`）。
2. 由于当前未接入付费 Apple Developer 官方代码签名与公证（仅内置 Ad-hoc 签名），浏览器下载的 `.dmg` 会附带系统隔离属性 `com.apple.quarantine`。在 Apple Silicon 与 macOS 15+ 上直接启动通常会提示**「“UsageSC”已损坏，无法打开」**（且 macOS 15 已移除右键「打开」绕过），这并非安装包损坏。
3. 在终端执行以下命令清除隔离标记后即可正常打开：

```bash
xattr -dr com.apple.quarantine /Applications/UsageSC.app
```

> 采用 Ad-hoc 签名时，后续版本升级可能导致 macOS 钥匙串（Keychain）再次请求凭据访问授权，属正常现象。

### Windows / Linux 说明

- **Windows**：SmartScreen 提示时选择「更多信息」→「仍要运行」。
- **Linux**：AppImage 在 Ubuntu 24.04+ 需先安装 `libfuse2t64`（`sudo apt install libfuse2t64`），`.deb` 安装包无此要求。

---

## 本地构建前置条件（后续编码阶段）

进入实际编码前，目标开发机需具备以下工具链（当前实测 `Node v22.21.0` 已就绪，其余环境配置详见 [docs/05-roadmap.md](./docs/05-roadmap.md)）：

- **Node.js** `>= 22.x`（配合 `pnpm >= 9.x`）
- **Go** `>= 1.24`（支持 `CGO_ENABLED=0` 静态编译）
- **Rust** `stable` 工具链（Windows 需配套 MSVC Build Tools 与 WebView2 Runtime）
