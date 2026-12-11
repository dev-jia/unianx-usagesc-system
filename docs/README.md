# UsageSC 设计规格文档中心

本目录沉淀了 `UsageSC` 的全套架构、数据、同步、安全、视觉与实施规范，作为 Phase 1–4 实现的单一事实来源（Single Source of Truth）。

---

## 文档索引

1. [01-architecture.md](./01-architecture.md) — **系统总体架构与低占用工程设计**：系统拓扑、规划的 Monorepo 结构、Tauri v2 ↔ Go Sidecar 生命周期与握手协议、20–35 MB 闲置内存预算、CLI 规范与本地 REST API 契约。
2. [02-data-and-collectors.md](./02-data-and-collectors.md) — **数据模型、采集器与计费引擎**：SQLite 完整 DDL、本地 AI 工具日志路径与增量去重规范（含 `~est` 估算策略）、隐私脱敏管道、模型定价与倍率引擎、5 小时滑动窗口及预算告警算法。
3. [03-sync-and-security.md](./03-sync-and-security.md) — **无服务端同步与端到端加密规范**：按设备分片零冲突目录结构、Push/Pull 增量状态机、WebDAV 与 GitHub/Gitea 适配器细节、PBKDF2-SHA256 + AES-256-GCM 二进制信封与 OS Keychain / CLI 凭据安全存储。
4. [04-ui-design-system.md](./04-ui-design-system.md) — **Vercel 风格视觉系统与桌面端前端架构**：严格对齐 `vercel.com/design.md` 与 `vercel.com/design.dark.md` 的反模式清单、Light/Dark CSS Tokens、Geist 字体排版、核心页面 IA、Vercel 分享卡片图导出与 Vue 3 `DataAdapter` 数据适配架构。
5. [05-roadmap.md](./05-roadmap.md) — **分期路线图与验收标准**：当前环境探针结论、Windows/跨平台环境准备、Phase 1–4 任务拆解与量化性能红线。

---

## 架构决策记录（ADR）汇总表

以下 12 项核心决策已锁定为本项目的基准约束，后续实现必须严格遵守：

| 编号 | 主题 | 选定方案 | 关键理由与取舍 |
| :--- | :--- | :--- | :--- |
| **ADR-01** | 数据采集边界 | **仅本地 AI 工具日志解析**（零云端账号 / API Key） | 零密钥泄露风险，按 `device_id` 天然隔离不产生云端账单重复统计，适合离线优先与低占用运行。 |
| **ADR-02** | 本地采集工具 | **10 个本地数据源**：Claude Code、OpenAI Codex CLI、Gemini CLI、OpenCode、Antigravity、MiniMax Code、IDE 插件（Cline / Roo Code / Cursor / Copilot Chat） | 覆盖主流 CLI / AI IDE Agent 与编辑器插件，兼顾 JSONL 流式、单文件重写 JSON 与 SQLite WAL 三种典型存储模型。 |
| **ADR-03** | 数据精度策略 | **精确与估算分离**（`is_estimated` 打标 + UI 显示 `~est`，支持按工具开关） | 避免缺失官方 `usage` 字段的 IDE 工具导致统计归零，同时保证精确账单审计不被估算数据污染。 |
| **ADR-04** | 端侧技术分工 | **Tauri v2 (Rust) 做桌面壳与托盘 + Go 做本地核心引擎** | Go 引擎可单一静态二进制脱离桌面运行于 Linux/WSL 无头环境，且通过 `modernc.org/sqlite` 实现零 CGO 跨平台编译。 |
| **ADR-05** | 低占用桌面形态 | **系统托盘常驻展示摘要 + 主窗口按需开关（关窗即销毁 WebView）** | 桌面闲置最大的内存来源是 WebView 渲染进程；关窗销毁可将闲置总 RSS 控制在 20–35 MB 级。 |
| **ADR-06** | 目标运行平台 | **Win / macOS / Linux 桌面 + Linux/WSL 无头 CLI 守护** | 无头服务器直接跑 Go CLI/Daemon，多设备通过 WebDAV / Git 同步后在各自桌面端或终端查看，不再维护静态 Web 面板。 |
| **ADR-07** | 跨端同步架构 | **无服务端同步（纯个人多设备 `device` 维度，不含 `member` 维度）**；首发支持 **WebDAV** + **GitHub/Gitea 私有仓** | 零服务器运维成本；按 `devices/<device_id>/` 分片使任意多台设备并发同步天然零写冲突。 |
| **ADR-08** | 隐私与加密 | **脱敏事件级元数据 + 可选 E2EE（PBKDF2-SHA256 + AES-256-GCM）** | 不上传 Prompt 与绝对路径；单次事件元数据经 gzip 后体积极小，基于 Go 标准库与 `x/crypto` 实现零 CGO 跨平台确定性加解密。 |
| **ADR-09** | 定价与币种 | **固定本地单一 `<data_dir>/pricing.json`（仅 LiteLLM，冷启动自动校验并整体原子替换）+ 内置快照兜底 + 自定义倍率 + USD/CNY** | 消除历史多源残留，离线可用且每次启动自动同步最新 LiteLLM 费率；自定义倍率覆盖中转站、折扣或等效订阅价值换算需求。 |
| **ADR-10** | 统计视图与输出 | 多维看板、会话与缓存剖析、5h 滑动窗口、预算原生通知、CLI `statusline`、**Vercel 风格分享卡片图（PNG/SVG）** | 聚焦高频个人用量分析与极简分享，明确**不包含** CSV/JSON 表格导出，保持功能聚焦。 |
| **ADR-11** | 前端技术与视觉 | **Vue 3 + TS + Vite + Tailwind CSS v4**，严格遵循 `vercel.com/design.md` & `design.dark.md`，中英双语 i18n | `DataAdapter` 隔离真实本地 `LocalGoAdapter` 与离线 `DemoAdapter`，自定义轻量 SVG 严控桌面端包体与 WebView 内存占用。 |
| **ADR-12** | 采集与同步调度 | **60 秒轻量增量轮询（开窗/CLI 即时刷新）+ 15 分钟有变更时远端批量同步** | 轮询基于 `mtime/size/byte_offset` 几乎零 CPU，避免 Windows 目录监听占用句柄及 GitHub 提交噪音。 |

---

## 编码前审阅核对清单

建议在研发与验收过程中，重点关注以下 5 个边界约束：

1. **IDE 插件路径覆盖**：见 [02-data-and-collectors.md](./02-data-and-collectors.md#27-ide--编辑器插件采集器) —— 请核对默认扫描的宿主目录（VS Code、Cursor、Windsurf、VS Code Insiders）是否覆盖你本机使用的编辑器，可在设置中维护自定义路径。
2. **E2EE 密钥口令丢失后果**：E2EE 为纯本地口令派生密钥，丢失口令无法从远端密文恢复历史分片，但本地 SQLite 仍保留完整历史，可重置口令后全量重推本机分片。
3. **隐私脱敏默认级别**：`project_tag` 默认提取项目目录末级名称（basename，如 `unianx-usagesc-system`），若担心项目名暴露可在设置中一键切换为 `SHA-256 短哈希` 或 `省略`。
4. **分享卡片视觉**：见 [04-ui-design-system.md](./04-ui-design-system.md#5-vercel-风格用量分享卡片图规范) —— 采用纯 SVG + 2x Offscreen Canvas 渲染，不引入 `html2canvas` 等重型依赖。
5. **无导出报表设计**：根据对齐结果，系统仅提供 **Vercel 风格分享卡片图（PNG/SVG）**，不包含 CSV/JSON 报表下载入口。
