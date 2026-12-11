# AGENTS.md

本文件为 `UsageSC` 仓库的协作与设计同步指引。

## 设计稿（Figma）

- **Figma 设计文件**：[UsageSC — AI Usage Tracker Design](https://www.figma.com/design/5KKcWnkCs6a7yKjM6GMEF1/usagesc-%E2%80%94-AI-Usage-Tracker-Design)
- **File Key**：`5KKcWnkCs6a7yKjM6GMEF1`

### 页面索引

| 页面 ID | 页面名称 | 说明 |
| :--- | :--- | :--- |
| `0:1` | `01 · Tokens & Components` | 760px 窄版设计令牌（`Color`、`Radii`、`Spacing` 变量集合）与基础母版组件（如 `TopNavBar`、`9:87`） |
| `1:2` | `02 · Desktop Overview (Light & Dark)` | 桌面端概览页浅色/深色设计 |
| `1:3` | `03 · Sessions & Models/Devices` | 会话明细与模型/设备分布页 |
| `1:4` | `04 · Settings & System Tray` | 设置页（`13:16` 桌面端设置 760px）与系统托盘/原生预算告警 |
| `1:5` | `05 · Share Cards & Mobile Web` | 分享卡片与窄屏/移动端适配 |
| `27:16` | `06 · Color Themes Review` | 多套配色主题变量集合参考；已落地到 `tokens.css`（`data-palette`） |

### UI 同步约定

- 修改前端页面布局、交互表单或设计令牌（`apps/web/src/views/`、`apps/web/src/components/`、`apps/web/src/styles/tokens.css`）时，应同步更新对应 Figma 页面与节点。
- 修改 Figma 时优先复用文件内的 `Color`、`Radii`、`Spacing` 本地变量与母版组件（如 `TopNavBar`），避免硬编码颜色或脱离自动布局。
- 字体约定：中文使用 `Noto Sans SC`，英文与 UI 标签使用 `Geist`，数值/路径/代码使用 `SF Mono`（系统字体；Figma 环境无 `SF Mono`，设计稿暂以 `Geist Mono` 代替；含中文的字符串不要使用等宽字体）。

## 项目结构

- `core/`：Go 核心引擎（本地日志采集器、SQLite 存储、定价与 5h 窗口计算、WebDAV / GitHub / Gitea 同步与 E2EE、REST/SSE 服务、CLI）
- `apps/web/`：Vue 3 + TypeScript + Tailwind CSS 前端界面
- `apps/desktop/`：Tauri v2 桌面壳（系统托盘、Sidecar 管理、OS Keychain 凭据存取）
- `scripts/`：构建辅助脚本（`build-sidecar.mjs`、`generate-icons.mjs`）
- `docs/`：架构、采集器、同步加密、UI 设计系统与路线图文档

## 常用构建与测试命令

- **Go 单元测试**：`go -C core test ./...`
- **构建桌面端 Go Sidecar**：`node scripts/build-sidecar.mjs`
- **前端类型检查与构建**：`npm --prefix apps/web run build`
- **前端单元测试**：`npm --prefix apps/web test`
- **Rust 桌面壳编译检查**：`cargo check --manifest-path apps/desktop/src-tauri/Cargo.toml`
