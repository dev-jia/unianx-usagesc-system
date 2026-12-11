# Vercel 风格视觉系统与桌面前端架构

本文档定义 `UsageSC` 的视觉规范（严格对齐 `https://vercel.com/design.md` 与 `https://vercel.com/design.dark.md`）、核心界面信息架构、Vercel 风格用量分享卡片图生成方案，以及由 **Vue 3 + TypeScript + Vite + Tailwind CSS v4** 构建、服务于 Tauri 桌面端（及本地开发预览）的前端架构。

---

## 1. 设计哲学与显式反模式清单

Vercel 设计系统的本质是 **「工程克制主义（Minimalism as an engineering principle）」**：界面本身是透明的容器，高密度的 Token、费用与时序曲线才是主角。

### 必须遵守的构造原则

1. **边框代替阴影**：用 `1px` 极细阴影边框（`box-shadow: 0 0 0 1px ...`）建立清晰的结构边界，仅在浮层（Popover / Tooltip / Modal）使用轻微层次阴影。
2. **字重与灰度代替装饰分块**：优先用字体字重（`400` / `500` / `600`）和精确灰阶区分信息主次，尽量减少无意义的分隔线与套娃卡片。
3. **Draw Each Border Once**：共享网格边框或列表分割线严禁双重叠加（避免半透明边界相交处产生发亮或发黑的接缝）。
4. **色彩仅作功能信号**：95% 面积保持纯粹黑白灰（Monochrome），仅交互焦点蓝（`#0070F3` / `#3291FF`）、状态小圆点（`size-2`）、图表序列与预算警戒（红/琥珀）使用彩色。

### 显式反模式清单（Explicit Anti-Patterns — 严禁出现）

- **禁止** 任何装饰性背景渐变、彩虹渐变文字、霓虹光晕球（Glowing Blobs）。
- **禁止** 大面积彩色背景填充卡片（如整块绿底/蓝底 KPI 卡片）。
- **禁止** 滥用毛玻璃（Glassmorphism）与大圆角气泡（所有控件保持锐利 `6px–12px`）。
- **禁止** 通用 AI 模板化的三栏图标居中介绍卡片或无信息密度的营销留白。
- **禁止** 英文文案使用全单词首字母大写（Title Case）——一律采用自然的 **Sentence case**（例如 `Total spend`, `Active 5h window`）。

---

## 2. Light (`design.md`) & Dark (`design.dark.md`) CSS Token 表

前端在 `src/styles/tokens.css` 中定义完整的语义化 CSS 变量，默认跟随系统 `prefers-color-scheme`，支持随时手动切换并持久化：

```css
/* =========================================================
   Light Theme — 对齐 vercel.com/design.md
   ========================================================= */
:root,
[data-theme="light"] {
  --ds-background-200: #fafafa;          /* 页面主画布 Canvas */
  --ds-background-100: #ffffff;          /* 卡片 / 面板 / 表格表面 */
  --ds-gray-100: #f2f2f2;                /* 控件默认微弱底色 / 开关轨道 */
  --ds-gray-200: #ebebeb;                /* 控件 Hover 底色 */
  --ds-gray-300: #e6e6e6;                /* 控件 Active 底色 */
  --ds-gray-400: #eaeaea;                /* 实色分割线 / Border */
  --ds-gray-700: #8f8f8f;                /* 占位符 / 禁用文字 */
  --ds-gray-900: #666666;                /* 次要说明文字 / 时间戳 */
  --ds-gray-1000: #171717;               /* 主文字 / 关键数字 */

  --ds-border-alpha: rgba(0, 0, 0, 0.08);
  --ds-shadow-border: 0 0 0 1px var(--ds-border-alpha);
  --ds-shadow-small: 0 2px 4px rgba(0, 0, 0, 0.04);
  --ds-shadow-menu: 0 4px 12px rgba(0, 0, 0, 0.08), 0 0 0 1px var(--ds-border-alpha);

  --ds-accent-blue: #0070f3;             /* 交互主色 / 焦点环 */
  --ds-accent-blue-bg: rgba(0, 112, 243, 0.08);
  --ds-status-success: #0070f3;          /* Vercel 习惯用蓝/绿小圆点表达健康态 */
  --ds-status-emerald: #17a34a;
  --ds-status-amber: #d97706;
  --ds-status-red: #e5484d;

  /* 热力图 5 阶单色灰度 (Light) */
  --ds-heat-0: #f2f2f2;
  --ds-heat-1: #d4d4d4;
  --ds-heat-2: #a3a3a3;
  --ds-heat-3: #525252;
  --ds-heat-4: #171717;
}

/* =========================================================
   Dark Theme — 对齐 vercel.com/design.dark.md
   ========================================================= */
[data-theme="dark"] {
  --ds-background-200: #000000;          /* 纯黑主画布 */
  --ds-background-100: #0a0a0a;          /* 卡片 / 面板抬升表面 */
  --ds-gray-100: #1a1a1a;                /* 控件默认底色 / Tooltip */
  --ds-gray-200: #1f1f1f;                /* 控件 Hover 底色 */
  --ds-gray-300: #292929;                /* 控件 Active 底色 */
  --ds-gray-400: #2e2e2e;                /* 实色分割线 / Border */
  --ds-gray-700: #666666;                /* 占位符 / 禁用文字 */
  --ds-gray-900: #a1a1a1;                /* 次要说明文字 / 时间戳 */
  --ds-gray-1000: #ededed;               /* 主文字（高对比不刺眼） */

  --ds-border-alpha: rgba(255, 255, 255, 0.14);
  --ds-shadow-border: 0 0 0 1px var(--ds-border-alpha);
  --ds-shadow-small: 0 2px 6px rgba(0, 0, 0, 0.4);
  --ds-shadow-menu: 0 8px 24px rgba(0, 0, 0, 0.7), 0 0 0 1px var(--ds-border-alpha);

  --ds-accent-blue: #3291ff;
  --ds-accent-blue-bg: rgba(50, 145, 255, 0.14);
  --ds-status-success: #3291ff;
  --ds-status-emerald: #45a557;
  --ds-status-amber: #f5a623;
  --ds-status-red: #ff6166;

  /* 热力图 5 阶单色灰度 (Dark) */
  --ds-heat-0: #161616;
  --ds-heat-1: #333333;
  --ds-heat-2: #5c5c5c;
  --ds-heat-3: #999999;
  --ds-heat-4: #ededed;
}
```

### 2.1 字体、间距与圆角规范

- **字体族**：
  - `--font-sans`: `'Geist', -apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei UI', sans-serif`（作为本地资源内嵌 `Geist Sans` WOFF2 子集，零外网 CDN 依赖）。
  - `--font-mono`: `'Geist Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`（所有 Token 数字、金额、百分比、时间戳、Model ID 强制开启 `font-variant-numeric: tabular-nums` 确保列对齐）。
- **字距（Tracking）**：
  - 大号 KPI 数值（`24px–32px`）与页面标题：`letter-spacing: -0.03em; font-weight: 600;`
  - 常规正文（`13px–14px`）与表格行：`letter-spacing: 0;`
- **圆角与布局宽度**：
  - 小徽标/Tag：`6px`；按钮/输入框/下拉：`8px`；主容器卡片：`10px`–`12px`。
  - **760px 窄边距紧凑布局**：桌面默认窗口尺寸 `760 × 820`，左右固定窄内边距 `20px`（核心内容净宽 `720px`）；在更宽窗口中内容居中定宽 `750–760px`（`max-width: 760px`），向下兼容窄窗口单栏布局（`>= 360px`）。

---

## 3. 界面信息架构（IA）与核心视图

应用采用 **无 Logo 极简顶栏 + 单行上下文筛选条 + 全宽单列流**，取消左上角 Logo 与右侧冗余文字按钮，保持极度克制的工具质感：

```text
+-------------------------------------------------------------------------+
|  概览   会话   模型与设备                     [↻●]  [🌐]  [☾/☀]  [⚙]   |
+-------------------------------------------------------------------------+
|  [今日 | 7天 | 30天 | 全年]       [全部设备 (3)] [全部工具] [含 ~est] [USD]  |
+-------------------------------------------------------------------------+
```

- **顶栏（`48px` 高）**：直接融入画布背景（无独立底色块，仅底部 `1px` 分割线），左侧仅保留 `概览` / `会话` / `模型与设备` 3 个核心主视图标签；右侧右对齐 **4 枚 `16×16` 线性图标按钮**——`同步（带在线状态小绿点）`、`语言切换`、`亮/暗主题`、`设置`。

### 3.1 `Overview` 总览页

1. **主次分层 Hairline KPI 卡片**（单外框 + 十字 `1px` 细分割线，不叠加双边框）：
   - **上排（主指标层）**：左右双栏超大等宽 `Geist Mono` 突出 **等效总费用（Total spend）**（含 `~est` 小徽标与上期环比）与 **总 Token 消耗（Total tokens）**（含 `输入 / 输出 / 缓存读` 拆解），**KPI 区域右上角内置极简 `分享` 图标按钮**（触发导出分享卡片）。
   - **下排（次指标层）**：紧贴水平细分割线，左右双栏展示 **缓存命中率（Cache efficiency）**（与估算节省金额）和 **5 小时滑动窗口（5h rolling window）**（已消耗 Token、横向细进度条与剩余重置倒计时）。
2. **全宽单列堆叠内容区（`720px` 净宽）**：
   - **每日消耗趋势图（自定义轻量 SVG）**：30 天堆叠柱状图（按工具/模型着色，最多保留 Top 5 + Other），背景为 `1px` 极淡水平虚线（`--ds-gray-400`），Hover 悬浮紧凑浮层。
   - **完整 52 周年度活动热力图**：利用 `720px` 全宽完整排布 **52 列 × 7 行（364 天）** 单色灰度矩阵 `--ds-heat-0..4`，点击任意方格下钻当日 `Sessions`。
   - **Top 模型消耗排行**：全宽极简横向比例条 + 等宽金额与缓存命中率对齐列。

### 3.2 `Sessions` 会话明细与缓存排查页

- **全宽紧凑列表 + 行内手风琴展开（Inline Accordion）**：列表展示 `时间`、`工具徽标`、`项目标签（脱敏）`、`模型`、`Token 总量`、`缓存命中 %`、`费用（含 ~est）`；点击任意会话行直接在行下方无缝展开 `bg/subtle` 剖析区，展示单轮 Token 瀑布条与缓存命中详情（绝不含 Prompt 原文）。

### 3.3 `Models & Devices` 多维对比页

- 上半区：个人多设备 3 栏 Hairline 卡片（如 `win-workstation`、`macbook-pro`、`wsl-dev`，按 `device_id` 分片零冲突）；
- 下半区：模型成本与缓存效率 6 列等宽矩阵表。

### 3.4 `Settings` 设置页

- **独立全宽单列分组流**：点击顶栏右侧齿轮图标进入（齿轮呈高亮态，左侧 3 个主 Tab 均为非激活态），取消左侧固定边栏以保留 `720px` 全宽；顶部提供一行紧凑锚点胶囊（`数据源` / `同步与加密` / `定价与币种` / `预算告警`）快速跳转：
  - **本地 AI 日志采集器**：展示全部本地工具探测状态、60 秒轻量增量轮询说明、自定义扫描路径弹窗配置，**为 Cursor / Copilot Chat 提供独立的 `Allow ~est estimation` 开关**。
  - **无服务端同步与端到端加密**：配置 WebDAV 或 GitHub / Gitea、15 分钟单 Commit 批量同步与 E2EE 加密口令。
  - **模型定价与预算阈值**：自定义倍率/汇率与日/月原生系统通知阈值。

---

## 4. 数据可视化方案（零重型图表库）

为严控前端包体与 WebView 内存占用，**不引入 ECharts、Chart.js、ApexCharts** 等大型图表库，所有图表均以 Vue 3 声明式自定义 SVG 组件实现（总代码量 `< 800` 行）：

- `TrendBarChart.vue`：支持响应式 `ResizeObserver`、Hover 十字准星、点击下钻；
- `ContributionHeatmap.vue`：SVG `<rect>` 矩阵，按日历周对齐，支持按 Token 或 Cost 分位着色；
- `BreakdownBar.vue`：极简比例条；
- 配色序列严格限制为高对比极简色板（例如 `#171717`/`#EDEDED` 主序列 + `#0070F3` + `#45A557` + `#F5A623` + `#8F8F8F`）。

---

## 5. Vercel 风格用量分享卡片图规范

在 KPI 区域右上角点击 **分享** 图标按钮，打开所见即所得卡片预览弹窗，支持一键导出高清 **PNG** 或矢量 **SVG**。

### 5.1 卡片版式与脱敏保证

- **支持尺寸**：`1200 × 630`（横版，适合 GitHub README / X / 博客）与 `1080 × 1350`（竖版，适合微信/手机分享）。
- **视觉元素**（完全复刻 `vercel.com/design.md` 与 `design.dark.md` 卡片风格）：
  - 顶栏：极简文本标题 `UsageSC · AI 用量总结` + 统计周期胶囊（如 `近 30 天 · 2026 年 12 月`）+ 设备数徽标（如 `3 台设备汇总`）；
  - 核心指标区：超大 `Geist Mono` 数字展示总 Token 与等效费用（若含估算则右下角带极小 `includes ~est` 说明）；
  - 中部：近 12 周或全期迷你灰度热力图点阵；
  - 底部：Top 3 模型与工具占比细条 + 生成日期；
  - **严格脱敏**：分享卡片图**绝不出现**设备主机名、项目目录名或会话 ID。

### 5.2 零 DOM 截图库导出管线

不使用易出错且体积庞大的 `html2canvas`：
1. 卡片本身由纯净、独立内联样式的 **SVG 模板**（`ShareCardSvg.vue`）渲染；
2. 导出 SVG 时直接序列化该 `<svg>` 节点并内嵌字体声明；
3. 导出 PNG 时将 SVG Blob 加载进 `Image` 对象，在离屏 `<canvas>` 上以 `2x` 分辨率绘制并调用 `canvas.toBlob('image/png')` 触发下载或复制到系统剪贴板。

---

## 6. Vue 3 桌面前端数据适配架构

`apps/web` 通过统一 `DataAdapter` 接口隔离真实本地引擎与离线开发预览数据源，**100% 复用页面、组件、图表、i18n 与视觉 Token**：

```typescript
export interface DataAdapter {
  readonly mode: 'desktop' | 'demo'
  getOverview(query: UsageQuery): Promise<OverviewResponse>
  getTimeseries(query: TimeseriesQuery): Promise<TimeseriesPoint[]>
  getHeatmap(year: number, query: UsageQuery): Promise<HeatmapResponse>
  getSessions(query: SessionsQuery): Promise<SessionsResponse>
  getSessionDetail(sessionHash: string, includeEst?: boolean): Promise<SessionDetailResponse>
  getWindow(windowHours?: number, tool?: string, includeEst?: boolean): Promise<WindowResponse>
  getDevices(includeEst?: boolean): Promise<DeviceSummary[]>
  triggerSync(opts?: { scan?: boolean; push?: boolean; pull?: boolean }): Promise<SyncTriggerResult>
}
```

### 双适配器职责对照

| 维度 | `LocalGoAdapter`（Tauri 桌面端 / Daemon 调试） | `DemoAdapter`（离线开发与 UI 预览） |
| :--- | :--- | :--- |
| **连接方式** | 调用 Tauri `invoke('get_engine_connection')` 获取 `127.0.0.1:<port>` 与一次性 Bearer Token（或在调试面板手动输入本地 `usagesc daemon` 地址），直连本机 Go HTTP API。 | 纯前端内存内置确定性示例数据集，零后端依赖。 |
| **加解密与同步** | 全部由本地 Go 后端 + OS Keychain 在后台完成，前端仅消费聚合后 JSON 与 SSE 状态事件。 | 模拟更新状态、采集器切换与触发同步反馈，供视觉与交互开发验证。 |
| **聚合计算** | 本地 SQLite 毫秒级聚合返回。 | 内存中实时按时间范围、工具、币种筛选计算。 |
| **设置页行为** | 全功能（采集器开关与自定义目录、定价更新与倍率覆写、预算告警、WebDAV/Git 同步与 E2EE 配置）。 | 与正式界面一致的表单与交互联调预览（不写本机磁盘）。 |

### 6.1 中英双语 i18n（跟随系统默认）

- 默认读取 `navigator.language`（`zh*` 自动激活简体中文，其余默认英文），支持顶栏/设置页一键切换；
- 所有技术指标保留标准英文专有名词（如 `Cache Read`、`Tokens`、`~est`、`5h Window`），中文界面下保持与 Vercel 极简工程风格一致的精炼中文标签（例如：`总等效费用`、`缓存命中率`、`活跃 5 小时窗口`）。
