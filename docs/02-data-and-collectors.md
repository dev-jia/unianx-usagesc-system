# 数据模型、采集器与计费引擎规范

本文档定义 `UsageSC` 的本地 SQLite 存储结构、5 类本地 AI 工具的日志路径探测与增量解析规范（含精确与 `~est` 估算机制）、隐私脱敏管道、模型定价与倍率引擎，以及 5 小时滑动窗口和预算告警算法。

---

## 1. 本地 SQLite 数据库设计

### 1.1 驱动与运行时配置

为保证 `Go` 核心引擎可在 Windows / macOS / Linux 上以 `CGO_ENABLED=0` 单一静态二进制无痛交叉编译，SQLite 驱动选用纯 Go 实现 **`modernc.org/sqlite`**。连接初始化时强制执行以下 PRAGMA：

```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA busy_timeout = 3000;
PRAGMA cache_size = -2000;      -- 限制页缓存上限为 2 MB，配合低内存目标
PRAGMA foreign_keys = ON;
PRAGMA temp_store = MEMORY;
```

数据库文件路径按 OS 规范存放：
- **Windows**：`%APPDATA%\usagesc\usagesc.db`
- **macOS**：`~/Library/Application Support/usagesc/usagesc.db`
- **Linux / WSL**：`$XDG_DATA_HOME/usagesc/usagesc.db`（回退 `~/.local/share/usagesc/usagesc.db`）

### 1.2 核心 DDL（Schema v1）

```sql
-- 1. 设备注册表（纯个人多设备模式，不含团队/成员维度）
CREATE TABLE IF NOT EXISTS devices (
    device_id      TEXT PRIMARY KEY,        -- 首次生成并持久化的 UUIDv4
    device_name    TEXT NOT NULL,           -- 可自定义显示名，默认 hostname
    os             TEXT NOT NULL,           -- windows / darwin / linux
    arch           TEXT NOT NULL,           -- amd64 / arm64
    is_local       INTEGER NOT NULL DEFAULT 0,
    last_seen_ms   INTEGER NOT NULL,
    last_synced_ms INTEGER NOT NULL DEFAULT 0
);

-- 2. 标准化 AI 用量事件表（同时作为同步分片的本地物化视图）
CREATE TABLE IF NOT EXISTS usage_events (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    device_id          TEXT NOT NULL,
    tool               TEXT NOT NULL,       -- claudecode / codex / gemini / opencode / cline / roocode / cursor / copilot
    external_id        TEXT NOT NULL,       -- 各工具内的幂等唯一标识（如 message_id:request_id 或行哈希）
    timestamp_ms       INTEGER NOT NULL,    -- UTC 毫秒时间戳
    month_key          TEXT NOT NULL,       -- 'YYYY-MM'（UTC），直接映射远端分片名
    day_key            TEXT NOT NULL,       -- 'YYYY-MM-DD'（按本地时区或查询动态分组的索引辅助列）
    session_id_hash    TEXT NOT NULL,       -- 经不可逆短哈希脱敏后的会话标识
    project_tag        TEXT NOT NULL DEFAULT '', -- 末级目录 basename / 哈希 / 空
    model              TEXT NOT NULL,       -- 规范化模型名，如 claude-sonnet-4-5 / gpt-5 / gemini-2.5-pro
    provider           TEXT NOT NULL DEFAULT '', -- anthropic / openai / google / deepseek / openrouter 等
    input_tokens       INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens   INTEGER NOT NULL DEFAULT 0,
    native_cost_usd    REAL,                -- 日志自带费用（无则为 NULL）
    computed_cost_usd  REAL NOT NULL DEFAULT 0.0, -- 定价引擎计算的等效费用（USD）
    is_estimated       INTEGER NOT NULL DEFAULT 0, -- 0=精确 usage，1=本地启发式估算 (~est)
    estimation_method  TEXT NOT NULL DEFAULT '',   -- '' | 'char_heuristic_v1'
    source_file_hash   TEXT NOT NULL DEFAULT '',   -- 用于局部文件失效重算（如 Gemini 单文件重写）
    updated_at_ms      INTEGER NOT NULL,
    UNIQUE(device_id, tool, external_id)
);

-- 高频查询复合索引
CREATE INDEX IF NOT EXISTS idx_events_time ON usage_events(timestamp_ms DESC);
CREATE INDEX IF NOT EXISTS idx_events_month_device ON usage_events(month_key, device_id);
CREATE INDEX IF NOT EXISTS idx_events_tool_time ON usage_events(tool, timestamp_ms DESC);
CREATE INDEX IF NOT EXISTS idx_events_model_time ON usage_events(model, timestamp_ms DESC);
CREATE INDEX IF NOT EXISTS idx_events_session ON usage_events(session_id_hash, timestamp_ms ASC);
CREATE INDEX IF NOT EXISTS idx_events_day ON usage_events(day_key, is_estimated);

-- 3. 文件/数据库断点续读检查点（支撑 60s 低开销增量扫描）
CREATE TABLE IF NOT EXISTS scan_checkpoints (
    file_path     TEXT PRIMARY KEY,
    tool          TEXT NOT NULL,
    mtime_ns      INTEGER NOT NULL DEFAULT 0,
    file_size     INTEGER NOT NULL DEFAULT 0,
    byte_offset   INTEGER NOT NULL DEFAULT 0, -- JSONL 已读取的精确字节偏移量
    last_cursor   TEXT NOT NULL DEFAULT '',   -- SQLite rowid/updated_at 或 JSON 消息计数游标
    updated_at_ms INTEGER NOT NULL
);

-- 4. 本地脏月分片追踪（驱动 15 分钟增量 Push）
CREATE TABLE IF NOT EXISTS dirty_shards (
    month_key     TEXT PRIMARY KEY,          -- 'YYYY-MM'
    dirty_since_ms INTEGER NOT NULL
);

-- 5. 远端同步状态缓存（避免重复拉取未变化分片）
CREATE TABLE IF NOT EXISTS sync_shard_state (
    device_id     TEXT NOT NULL,
    month_key     TEXT NOT NULL,
    remote_sha256 TEXT NOT NULL,
    remote_etag   TEXT NOT NULL DEFAULT '',
    event_count   INTEGER NOT NULL DEFAULT 0,
    encrypted     INTEGER NOT NULL DEFAULT 0,
    synced_at_ms  INTEGER NOT NULL,
    PRIMARY KEY (device_id, month_key)
);

-- 6. [已废弃] 历史模型定价表（现改为由 <data_dir>/pricing.json 单一 LiteLLM 文件驱动，仅保留 DDL 以兼容旧库）
CREATE TABLE IF NOT EXISTS pricing_rates (
    model_pattern       TEXT PRIMARY KEY,    -- 精确模型名或前缀通配
    provider            TEXT NOT NULL DEFAULT '',
    input_per_1m        REAL NOT NULL DEFAULT 0.0,
    output_per_1m       REAL NOT NULL DEFAULT 0.0,
    cache_read_per_1m   REAL NOT NULL DEFAULT 0.0,
    cache_write_per_1m  REAL NOT NULL DEFAULT 0.0,
    reasoning_per_1m    REAL NOT NULL DEFAULT 0.0,
    source              TEXT NOT NULL DEFAULT 'builtin', -- builtin / litellm
    updated_at_ms       INTEGER NOT NULL
);

-- 7. 用户自定义单价与折扣倍率覆写表
CREATE TABLE IF NOT EXISTS pricing_overrides (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    tool                TEXT NOT NULL DEFAULT '*', -- '*' 表示所有工具，或指定如 claudecode
    model_pattern       TEXT NOT NULL,             -- 支持 glob/前缀，如 'claude-*' 或 '*'
    multiplier          REAL NOT NULL DEFAULT 1.0, -- 倍率（例如中转站 0.2、订阅折算）
    input_per_1m        REAL,                      -- NULL 表示沿用基准价乘以 multiplier
    output_per_1m       REAL,
    cache_read_per_1m   REAL,
    cache_write_per_1m  REAL,
    priority            INTEGER NOT NULL DEFAULT 100
);

-- 8. 预算规则与原生告警记录
CREATE TABLE IF NOT EXISTS budget_rules (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    name            TEXT NOT NULL,
    period          TEXT NOT NULL,           -- 'daily' | 'monthly'
    scope_tool      TEXT NOT NULL DEFAULT '*',
    metric          TEXT NOT NULL,           -- 'cost_usd' | 'total_tokens'
    limit_value     REAL NOT NULL,
    warn_percent    INTEGER NOT NULL DEFAULT 80,
    enabled         INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS alert_history (
    rule_id         INTEGER NOT NULL,
    period_key      TEXT NOT NULL,           -- '2026-12-10' 或 '2026-12'
    level           TEXT NOT NULL,           -- 'warn' | 'exceeded'
    triggered_at_ms INTEGER NOT NULL,
    PRIMARY KEY (rule_id, period_key, level)
);
```

---

## 2. 5 类本地 AI 工具采集器规范

所有采集器均实现统一 Go 接口：

```go
type Collector interface {
    Name() string
    DiscoverPaths(cfg Config) ([]SourceTarget, error)
    Scan(ctx context.Context, target SourceTarget, cp Checkpoint) (ScanResult, error)
}
```

### 2.1 Claude Code (`claudecode`)

- **默认探测路径**：
  - macOS / Linux：`~/.claude/projects/**/*.jsonl`（若配置 `CLAUDE_CONFIG_DIR` 则优先读取 `$CLAUDE_CONFIG_DIR/projects/**/*.jsonl`）
  - Windows：`%USERPROFILE%\.claude\projects\**\*.jsonl`
- **关键字段解析**：
  - 仅提取 `type == "assistant"` 且包含 `message.usage` 的行；
  - 字段映射：
    - `model` <- `message.model`
    - `input_tokens` <- `message.usage.input_tokens`
    - `output_tokens` <- `message.usage.output_tokens`
    - `cache_write_tokens` <- `message.usage.cache_creation_input_tokens`（含 5m/1h 分层时累加）
    - `cache_read_tokens` <- `message.usage.cache_read_input_tokens`
    - `native_cost_usd` <- 顶层 `costUSD`（若存在）
    - `project_tag` <- 从上级目录编码名称或事件 `cwd` 提取末级目录名
- **核心防坑点**：
  - **流式重复块去重**：Claude Code 流式输出期间可能对同一次 API 响应写入多条带相同 `message.id` 或 `requestId` 的 JSONL 行（最后一条才包含完整的 `output_tokens`）。因此 `external_id` 构造为 `<message.id>:<requestId>`（缺失时回退 `<file_hash>:<line_offset>`），写入数据库采用 `ON CONFLICT(device_id, tool, external_id) DO UPDATE` 覆盖为最新完整用量，严禁直接累加。
  - **增量读取**：通过 `byte_offset` 仅读取追加行；若发现末行尚无 `\n`（正在写入半行），保留偏移量到上一完整换行符，等下个 60 秒周期再读。
- **精度标识**：`is_estimated = 0`（精确）。

### 2.2 OpenAI Codex CLI (`codex`)

- **默认探测路径**：
  - macOS / Linux：`~/.codex/sessions/**/rollout-*.jsonl`（优先 `$CODEX_HOME/sessions/...`）
  - Windows：`%USERPROFILE%\.codex\sessions\**\rollout-*.jsonl`
- **关键字段解析**：
  - 监听会话元数据行 `session_meta`（获取 `session_id`、`cwd`、`model_provider`）以及 `turn_context`（获取当前生效 `model`）；
  - 提取 `event_msg` 中 `payload.type == "token_count"` 的统计块。
- **核心防坑点**：
  - **累计值 vs 单次增量区分**：Codex 日志中的 `token_count.info` 同时可能包含 `total_token_usage`（会话从头至今的累计总量）与 `last_token_usage`（本轮新增量）。采集器优先读取 `last_token_usage`；若仅存在 `total_token_usage`，则在单文件顺序扫描中维护 `prevTotal`，用 `delta = currentTotal - prevTotal` 计算单步增量（当 `currentTotal < prevTotal` 说明会话重置，重新以当前值作为基准）。
  - 提取 `reasoning_output_tokens` 映射至 `reasoning_tokens`，`cached_input_tokens` 映射至 `cache_read_tokens`。
- **精度标识**：`is_estimated = 0`（精确）。

### 2.3 Gemini CLI (`gemini`)

- **默认探测路径**：
  - 默认：`~/.gemini/tmp/**/chats/session-*.json` 及 `~/.gemini/tmp/**/*.json(l)`（支持 `$GEMINI_DATA_DIR` 或自定义路径覆写）
- **关键字段解析**：
  - 读取会话 JSON 中的 `sessionId`、`projectHash` 与 `messages[]` 列表；
  - 提取 `type == "gemini"` 消息下的 `tokens` 对象：
    - `input_tokens` <- `tokens.input`
    - `output_tokens` <- `tokens.output`
    - `cache_read_tokens` <- `tokens.cached`
    - `reasoning_tokens` <- `tokens.thoughts`
    - 工具调用消耗 `tokens.tool` 并入 `output_tokens`（并在模型计价时统一按输出计费，或保留原始拆解于调试信息）。
- **核心防坑点**：
  - **整文件重写而非追加**：Gemini CLI 会在同一会话每次对话结束时**重写整个 `session-*.json`**。因此不能使用 `byte_offset` 续读；当文件 `mtime_ns` 或 `file_size` 变化时全量解析该小文件，以 `<sessionId>:<messageId_or_index>` 作为 `external_id` 幂等 `UPSERT`。
- **精度标识**：`is_estimated = 0`（精确）。

### 2.4 OpenCode (`opencode`)

- **默认探测路径**：
  - Linux：`~/.local/share/opencode/opencode.db`（尊重 `$XDG_DATA_HOME`）
  - macOS：`~/.local/share/opencode/opencode.db`（兼查 `~/Library/Application Support/opencode/opencode.db`）
  - Windows：`%APPDATA%\opencode\opencode.db`（兼查 `%LOCALAPPDATA%\opencode\opencode.db`）
  - 历史兼容：若早期版本存在 `~/.local/share/opencode/storage/message/*.json`，一并兼容扫描。
- **关键字段解析**：
  - 读取 SQLite `message` / `session_message` 及 `session` 表（兼容新版 JSON-in-TEXT 列与旧版列结构）：
    ```json
    {
      "tokens": { "input": 0, "output": 0, "reasoning": 0, "cache": { "read": 0, "write": 0 } },
      "cost": 0.0
    }
    ```
  - 仅处理 `role == "assistant"` 且 `tokens` 非空的记录；`external_id` 使用数据库中的消息唯一 `id`。
- **核心防坑点**：
  - **SQLite WAL 并发读写锁**：OpenCode 运行时以 WAL 模式写入 `opencode.db-wal`。`usagesc` 必须以只读模式打开：`file:<path>?mode=ro&immutable=0&_busy_timeout=2000`；若在 Windows 上遭遇短暂文件锁冲突，回退策略为把 `opencode.db`、`opencode.db-wal`、`opencode.db-shm` 原子拷贝至临时只读快照目录读取后立即清理。
  - **增量游标**：`scan_checkpoints.last_cursor` 记录已读取的最大 `time_updated`（或 `rowid`），仅拉取新增或最近更新的消息行。
- **精度标识**：`is_estimated = 0`（精确）。

### 2.5 Antigravity (`antigravity`)

- **默认探测路径**：
  - 跨平台默认：`~/.gemini/antigravity/brain/**/transcript.jsonl`、`~/.gemini/antigravity-cli/brain/**/transcript.jsonl`（若设置 `ANTIGRAVITY_DATA_DIR`，优先扫描 `$ANTIGRAVITY_DATA_DIR/brain/**/transcript.jsonl`）
- **关键字段解析**：
  - 仅提取 `source == "MODEL"` 且 Token 总量大于 0 的步骤行；
  - 字段映射：
    - `model` <- `model`
    - `input_tokens` <- `input_tokens`
    - `output_tokens` <- `output_tokens`
    - `cache_read_tokens` <- `cache_read_tokens`
    - `reasoning_tokens` <- `reasoning_tokens`
    - `timestamp_ms` <- `created_at`
    - `session_id_hash` <- 从路径 `.../brain/<conversation_id>/.system_generated/logs/transcript.jsonl` 提取 `<conversation_id>` 后加盐哈希
- **核心防坑点**：
  - **严格排除 `transcript_full.jsonl`**：同一目录下存在完整负载镜像文件 `transcript_full.jsonl`，采集器精确匹配文件名 `transcript.jsonl` 避免重复计数。
  - **未收录预览模型按同家族参考价计费**：若本地出现未收录的新预览版模型（如 `gemini-4-*`），按同家族旗舰/Flash 参考价（`gemini-2.5-flash` 或 `gemini-3-pro`）计算等值成本，用户可通过 `pricing_overrides` 按 `tool="antigravity"` 设倍率为 `0` 查看纯配额场景。
- **精度标识**：`is_estimated = 0`（精确）。

### 2.6 MiniMax Code (`minimaxcode`)

- **默认探测路径**：
  - 跨平台默认：`~/.minimax/v2/sessions/**/*.jsonl`（如 `messages.jsonl`）、`~/.minimax/v2/sqlite/*.sqlite`（如 `runtime-state.sqlite`）及历史 `~/.minimax/sessions/**/*.jsonl`（支持 `$MINIMAX_DATA_DIR` 覆写）
- **关键字段解析**：
  - JSONL 与 SQLite 双源解析（兼容平面字段及嵌套 `usage`/`tokens` 对象），提取 `role == "assistant"` / `"model"` 记录，默认模型映射 `minimax-m2.5`、供应商 `minimax`；
  - SQLite 使用 `PRAGMA table_info` 自适应探测消息表与列，WAL 只读模式（`_busy_timeout=2000` + Windows 临时快照回退）并以 `rowid` 作为游标增量扫描。
- **核心防坑点**：
  - **JSONL 与 SQLite 跨源去重**：两类存储可能同时记录同一条 `msg_id`，采集器统一采用 `msg_id` 构造 `external_id`，依赖 `UNIQUE(device_id, tool, external_id)` 自动合并去重。
- **精度标识**：`is_estimated = 0`（精确）。

### 2.7 IDE / 编辑器插件采集器

统一扫描宿主编辑器配置目录：
- **Windows**：`%APPDATA%\Code\User\`、`%APPDATA%\Code - Insiders\User\`、`%APPDATA%\Cursor\User\`、`%APPDATA%\Windsurf\User\`
- **macOS**：`~/Library/Application Support/{Code,Code - Insiders,Cursor,Windsurf}/User/`
- **Linux**：`~/.config/{Code,Code - Insiders,Cursor,Windsurf}/User/`

覆盖以下 4 类插件，按数据源特征分为「精确读取」与「精确优先 + 可选本地估算」：

| 插件 | 本地文件位置 | 解析字段 | 精度策略 |
| :--- | :--- | :--- | :--- |
| **Cline** (`cline`) | `globalStorage/saoudrizwan.claude-dev/tasks/<taskId>/ui_messages.json`（及 `api_conversation_history.json` 辅助确定模型） | 解析 `say == "api_req_started"` 文本 JSON 中的 `tokensIn`、`tokensOut`、`cacheWrites`、`cacheReads`、`cost` | **精确** (`is_estimated = 0`) |
| **Roo Code** (`roocode`) | `globalStorage/rooveterinaryinc.roo-cline/tasks/<taskId>/ui_messages.json` | 同 Cline 结构，额外兼容多模型模式与自定义 API 配置标记 | **精确** (`is_estimated = 0`) |
| **Cursor** (`cursor`) | `globalStorage/state.vscdb` 与 `workspaceStorage/*/state.vscdb`（`ItemTable` / `cursorDiskKV` 中的 `composerData`、`aiService.generations`） | 优先提取新版记录中自带的 `tokenCount` / `usage` 字段 | **精确优先 + 可选估算**（见 2.8） |
| **GitHub Copilot Chat** (`copilot`) | `workspaceStorage/*/chatSessions/*.json` 及 `globalStorage/github.copilot-chat/` | 优先提取 `result.metadata.usage` / `promptTokens` / `completionTokens` | **精确优先 + 可选估算**（见 2.8） |

### 2.8 精确与估算分离机制（`~est`）

当 Cursor 或 Copilot Chat 某条记录在本地只保留了对话结构或字符内容，缺乏上游返回的精确 `usage` 字段时，按以下规则处理：

1. **按工具独立开关**：配置项 `collectors.cursor.allow_estimation`、`collectors.copilot.allow_estimation` 默认为 `true`（可在设置页或 CLI 按工具独立关闭；关闭后跳过无精确 `usage` 的记录）。
2. **本地轻量估算算法 (`char_heuristic_v1`)**：
   - 在内存扫描瞬间计算输入与输出文本字节特征，**随即丢弃原始文本，绝不落盘或同步**：
     - ASCII 字符：按 `4 chars ≈ 1 token` 估算；
     - 非 ASCII（CJK 等多字节字符）：按 `1.5 chars ≈ 1 token` 估算；
     - 多轮上下文累计补偿：若会话缺少单轮完整上下文长度，按当前任务历史消息窗口累加折算并做封顶保护。
3. **显式打标与 UI 隔离**：
   - 估算记录写入 `is_estimated = 1, estimation_method = 'char_heuristic_v1'`；
   - UI 与 CLI 所有汇总数值支持一键切换「含估算 / 仅精确」，当结果包含任意 `is_estimated = 1` 记录时，金额/Token 右侧明确渲染 `~est` 徽标与 Tooltip 说明估算占比。

---

## 3. 隐私脱敏管道

采集器工作在**严格白名单模式**下，所有数据在写入 `usage_events` 与同步分片前必须经过脱敏处理器（Sanitizer）：

| 原始信息 | 采集阶段处理 | 本地 SQLite 保留 | 远端同步保留 |
| :--- | :--- | :--- | :--- |
| Prompt / 回答正文 / 代码块 / Tool 参数 | 解析所需字符数后**立即内存丢弃** | **永不存储** | **永不上传** |
| 本机完整路径（如 `C:\Users\alice\work\secret-proj`） | 提取末级目录名或转哈希 | `project_tag`（默认 `secret-proj`，可选哈希/空） | 同左（用户可设为 `hash` 或 `none` 同步脱敏） |
| 原始 `session_id` / 文件名 UUID | 使用 `HMAC-SHA256(global_salt, raw_session_id)[:16]` 截断 | `session_id_hash` | `session_id_hash` |
| API Key / Bearer Token / 环境变量 | 从不读取或直接忽略 | **永不存储** | **永不上传** |

> [!IMPORTANT]
> 由于跨设备可能需要识别同一个同步会话文件，同一用户在多设备间若配置了同步，`global_salt` 可由同步配置导出或基于同一设备稳定生成；`session_id_hash` 为 16 字节 hex 短哈希，不暴露本地原始路径或文件名。

---

## 4. 模型定价与币种换算引擎

### 4.1 三层价格解析优先级

单条 `usage_events` 记录计算 `computed_cost_usd` 时按以下优先级生效：

1. **用户自定义覆写 (`pricing_overrides`)**：按 `priority` 升序匹配 `(tool, model_pattern)`，支持：
   - **仅设倍率 `multiplier`**（典型场景：某 API 中转站 0.2 折、或按官方价换算订阅等效价值时设为 `1.0`）：在基准价格上整体乘以 `multiplier`。
   - **直接覆写单价**：显式指定 `input_per_1m` / `output_per_1m` 等分项单价，并叠加 `multiplier`。
2. **标准定价目录 (`<data_dir>/pricing.json`)**：
   - 模型名先经过规范化别名映射（如去掉日期后缀 `claude-sonnet-4-5-20250929` 优先精确匹配，未命中则去日期回退到 `claude-sonnet-4-5`）；
   - 按分项累加：
     $$\text{Cost}_{\text{USD}} = \frac{T_{\text{in}} \cdot P_{\text{in}} + (T_{\text{out}} + T_{\text{reason}}) \cdot P_{\text{out}} + T_{\text{cache\_r}} \cdot P_{\text{cache\_r}} + T_{\text{cache\_w}} \cdot P_{\text{cache\_w}}}{10^6}$$
     *(注：部分模型将 `reasoning_tokens` 单独计价或并入 `output_tokens`，由定价表字段统一表达；长上下文超过 200K 的模型支持可选阶梯加价系数。)*
3. **日志原生费用回退 (`native_cost_usd`)**：当本地日志自带精确 `costUSD` 且模型未命中任何定价规则（例如全新刚发布模型）时，直接采用 `native_cost_usd`。

### 4.2 单一 LiteLLM 定价文件与冷启动自动更新

- 固定使用本地 `<data_dir>/pricing.json` 存储 LiteLLM 原始 JSON；更新时先完整下载并校验解析出有效费率，再通过同目录临时文件 + `fsync` + `os.Rename` 整体原子替换旧文件与内存费率，避免历史多源数据残留或半截写入损坏。
- 仅采用 **LiteLLM**（`model_prices_and_context_window.json`，保留 GitHub Raw + jsDelivr 镜像自动回退）：Go daemon 冷启动时在后台异步拉取一次，成功后仅补算历史上费用 `<= 0` 的事件；设置页按钮或 `usagesc pricing update` 手动触发时全量重算历史事件费用（仍保留 `pricing_overrides` 自定义倍率）。
- 二进制通过 `//go:embed pricing_snapshot.json` 内嵌一份兜底快照：仅当本地尚无 `pricing.json`（或文件损坏）且尚未联网拉取成功时临时回退使用，不反向写入覆盖 `pricing.json`。
- 支持 **USD / CNY** 双币种切换：内置默认参考汇率（如 `7.25`），允许用户自定义固定汇率。

---

## 5. 5 小时滑动窗口与预算告警算法

### 5.1 5 小时滚动窗口（Active Block）切分

参考 Claude Code 等订阅制工具的 5 小时计费块限流机制，系统提供独立窗口分析视图：

1. 选取最近 48 小时内指定工具（或全部工具）的事件按 `timestamp_ms` 升序排列；
2. 首个尚未归属任何块的事件 $e_0$ 开启一个窗口块：$\text{BlockStart} = \text{floor\_hour}(e_0.\text{timestamp})$（整点对齐或首条触发对齐可选，默认**首条消息时刻起算**，与真实限额触发最接近），$\text{BlockEnd} = \text{BlockStart} + 5\text{ hours}$；
3. 落入 $[\text{BlockStart}, \text{BlockEnd})$ 的事件归入该块；若后续出现超出 $\text{BlockEnd}$ 的新事件，则开启下一个 5 小时窗口块；
4. 若当前时间 `now < 当前最新块的 BlockEnd`，该块标记为 **Active Window**：
   - 计算当前块内总 Token、总等效费用、已过时间、**剩余重置倒计时**（`BlockEnd - now`）；
   - 计算当前窗口 **Burn Rate**（tokens/min 与 USD/hour）及按当前速率到窗口结束时的线性投影消耗。

### 5.2 预算阈值与原生告警机制

- 在每轮 60 秒本地扫描完成且发现新增消耗时，评估所有 `enabled = 1` 的 `budget_rules`：
  - `daily` 规则统计本地自然日 `00:00` 至今的汇总；`monthly` 规则统计当月 1 日至今汇总。
  - 若 `current >= limit_value` 触发 `exceeded`；否则若 `current >= limit_value * warn_percent / 100` 触发 `warn`。
- **防刷屏去重**：写入 `alert_history(rule_id, period_key, level)` 主键约束，同一周期同一等级仅触发一次原生桌面通知（通过 SSE `budget_alert` 交由 Tauri 系统通知弹出）。
