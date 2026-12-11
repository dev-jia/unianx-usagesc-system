# 无服务端同步与端到端加密（E2EE）规范

`UsageSC` 完全不依赖自建同步后端服务器，纯个人多设备场景下通过 **WebDAV** 或 **GitHub / Gitea 私有仓库** 实现离线优先、零写冲突的多端同步，让各桌面端与无头 CLI 彼此汇总多设备统计数据。

---

## 1. 按设备分片的零冲突目录布局

### 1.1 远端存储树结构

在远端根目录（WebDAV 指定目录或 Git 仓库根目录 / 指定前缀路径）下固定维护如下结构：

```text
<sync-root>/
├── schema_version.json               # 协议版本号，例如 {"version": 1}
└── devices/
    ├── <device_id_A>/
    │   ├── meta.json                 # 设备元数据与加密状态描述
    │   ├── index.json                # 本设备所有月分片的摘要索引
    │   └── shards/
    │       ├── 2026-11.jsonl.gz      # 明文模式：gzip 压缩的脱敏事件 JSONL
    │       └── 2026-12.jsonl.gz.enc  # E2EE 模式：二进制加密信封
    └── <device_id_B>/
        ├── meta.json
        ├── index.json
        └── shards/
            └── 2026-12.jsonl.gz.enc
```

> **为什么天然零写冲突？**
> 系统采用纯个人多设备模型，**每台设备有且仅有权写入自己 `devices/<device_id>/` 目录下的文件**，对其他设备目录严格只读。因此无论多少台电脑同时执行同步，均不可能发生同一个远端文件的并发覆盖冲突。

### 1.2 元数据与分片 JSON 格式

#### `meta.json`

```json
{
  "schema_version": 1,
  "device_id": "d8f3a1c0-4b2e-4f91-9e12-9b1c2d3e4f5a",
  "device_name": "macbook-pro",
  "os": "darwin",
  "arch": "arm64",
  "updated_at_ms": 1796865541000,
  "encryption": {
    "mode": "e2ee-v1",              // "none" | "e2ee-v1"
    "kdf": "pbkdf2-sha256",
    "iterations": 600000,
    "key_check": "a94f1c8e2b70..."  // 使用派生密钥对固定常量签名/加密校验摘要，用于快速判别口令错误
  }
}
```

#### `index.json`

```json
{
  "updated_at_ms": 1796865541000,
  "shards": {
    "2026-12": {
      "file": "shards/2026-12.jsonl.gz.enc",
      "sha256": "e3b0c44298fc1c149afbf4c8996fb924...",
      "bytes": 48120,
      "event_count": 1428,
      "encrypted": true,
      "updated_at_ms": 1796865541000
    }
  }
}
```

#### 解压/解密后的分片单行记录（`YYYY-MM.jsonl`）

每行一条严格脱敏的事件 JSON，保留全部计费与维度分析所需的轻量字段（不含 Prompt 正文、绝对路径、文件名）：

```json
{"id":"019412...","ts":1796865120000,"tool":"claudecode","sid":"9a81f02c7e11","proj":"unianx-usagesc-system","model":"claude-sonnet-4-5","prov":"anthropic","in":1240,"out":580,"cr":18400,"cw":3200,"rs":0,"nc":null,"est":0}
```

---

## 2. 统一同步状态机与时序

Go 同步引擎每 15 分钟检查一次：若 `dirty_shards` 非空或距上次远端 Pull 已超过间隔，则执行 Push + Pull（亦支持用户手动一键触发）。

```mermaid
sequenceDiagram
    participant DB as Local SQLite
    participant Sync as Go Sync Engine
    participant Remote as WebDAV / Git Repo

    Note over Sync: 1. Push Phase (Only Dirty Months)
    Sync->>DB: Query dirty_shards (e.g. 2026-12)
    alt Has dirty months
        Sync->>DB: Export all events for 2026-12 & device_id
        Sync->>Sync: Serialize JSONL -> gzip -> Optional AES-256-GCM
        Sync->>Remote: Upload changed shards + index.json + meta.json
        Sync->>DB: Clear dirty_shards & update last_synced_ms
    end

    Note over Sync: 2. Pull Phase (Other Devices)
    Sync->>Remote: List devices/ directories
    loop For each remote device_id != local
        Sync->>Remote: Fetch remote index.json (with ETag / SHA check)
        alt Remote shard sha256 != local sync_shard_state
            Sync->>Remote: Download changed month shard
            Sync->>Sync: Optional Decrypt -> Gunzip -> Parse JSONL
            Sync->>DB: Idempotent UPSERT usage_events + update sync_shard_state
        end
    end
```

---

## 3. 统一存储抽象接口

Go 核心引擎定义无状态存储接口，所有同步渠道均实现该契约：

```go
type SyncStorage interface {
    Name() string
    TestConnection(ctx context.Context) error
    ListDevices(ctx context.Context) ([]string, error)
    GetFile(ctx context.Context, relPath string, ifNoneMatch string) (data []byte, etag string, notModified bool, err error)
    PutBatch(ctx context.Context, commitMsg string, files []BatchFile) error
}
```

> 使用 `PutBatch` 而非单文件逐个写入，目的是让 GitHub / Gitea 适配器能够在一次 15 分钟同步中把多个变更分片、`index.json` 和 `meta.json` **合并为单个 Git Commit**。

---

## 4. WebDAV 适配器规范

- **兼容目标**：坚果云（Nutstore）、Nextcloud、ownCloud、Alist、Caddy WebDAV 等标准 RFC 4918 服务端。
- **认证方式**：HTTPS + Basic Auth（强烈建议在坚果云等平台使用专属「应用密码」而非主账号密码）。
- **核心协议细节**：
  1. 首次同步或新建月分片目录时，自动发送 `MKCOL` 逐级确保 `devices/<device_id>/shards` 存在（兼容 405 Method Not Allowed / 301 幂等忽略）。
  2. `ListDevices` 使用 `PROPFIND`（`Depth: 1`）列举 `devices/` 下的直接子目录名。
  3. 下载远端 `index.json` 时携带 `If-None-Match: <etag>`，命中 `304 Not Modified` 直接跳过。
  4. **限流防护**：部分公有网盘（如坚果云）对短时并发请求严格限流（429/503）。适配器内置串行队列 + 请求最小间隔（如 150 ms）+ `Retry-After` 指数退避重试。

---

## 5. GitHub / Gitea 私有仓库适配器规范

### 5.1 GitHub 私有仓库

- **最小权限认证**：要求用户创建 **Fine-grained Personal Access Token (PAT)**，仅授予单个私有仓库的 `Contents: Read and write` 权限（不请求 `repo` 全权）。
- **单 Commit 批量写入（Git Data API）**：
  为避免一个季度同步产生上百个零碎 Commit，Push 阶段采用 GitHub Git Data API 原子提交：
  1. `GET /repos/{owner}/{repo}/git/ref/heads/{branch}` 获取最新 `headSHA` 与 `baseTreeSHA`；
  2. 为本批变更文件并行 `POST /git/blobs`（Base64 编码二进制内容）取得各自 `blobSHA`；
  3. `POST /git/trees` 基于 `baseTreeSHA` 构建新树；
  4. `POST /git/commits` 生成一条提交（例如 `sync(macbook-pro): update 2026-12 (+142 events)`）；
  5. `PATCH /git/refs/heads/{branch}` fast-forward 更新分支指针（若期间远端被人为修改返回 409/422，自动退避重试一次）。
- **高效增量读取**：
  - `ListDevices` 与拉取分片索引时使用 `GET /repos/{owner}/{repo}/git/trees/{branch}?recursive=1` 配合 `If-None-Match`（ETag），一次请求即可拿到全仓所有设备分片的 `blob sha`；仅有 `blob sha` 发生变化的远端文件才调用 `GET /git/blobs/{sha}` 下载。

### 5.2 Gitea 私有仓库

- 兼容自建 Gitea（`>= 1.19`）与 Forgejo，支持填写自定义实例地址（如 `https://git.example.com`）与 API Token（`write:repository` 权限）。
- 优先使用 Gitea 批量文件提交接口 `POST /api/v1/repos/{owner}/{repo}/contents`（单 Commit 写入多文件），若目标旧版本 Gitea 不支持批量接口则自动降级为顺序 `PUT/POST` 单文件接口。
- 桌面端配置允许可选「跳过自定义自签名 TLS 证书校验（仅限内网自建 Gitea）」开关（默认关闭）。

---

## 6. 可选 E2EE 端到端加密协议规范

当用户开启 E2EE 时，所有上传的月分片（`*.jsonl.gz.enc`）均在本地完成压缩与加密，远端（包括 GitHub / 网盘服务商）完全无法获知任何用量数值、模型名或项目标签。

### 6.1 加密算法选型理由

选用 **`PBKDF2-HMAC-SHA256`（密钥派生）+ `AES-256-GCM`（认证加密）**，基于 Go 标准库（`crypto/aes`, `crypto/cipher`, `golang.org/x/crypto/pbkdf2`）即可实现无 CGO、跨平台确定性的加密与完整认证校验，无需引入任何外部密码学 C 依赖。

### 6.2 二进制信封格式（`USAGSC01`）

```text
+-------------------+--------+------------+----------+----------+------------------------+
| Magic (8 bytes)   | Alg(1) | Iter (4 B) | Salt(16) | Nonce(12)| Ciphertext + GCM Tag   |
| "USAGSC01"        | 0x01   | uint32 BE  | random   | random   | (N + 16 bytes)         |
+-------------------+--------+------------+----------+----------+------------------------+
|<----------------------- 41 bytes Header (Authenticated as GCM AAD) ------------------->|
```

- **Header 校验（AAD）**：将前 41 字节完整传入 AES-GCM 的 `AdditionalData`（AAD），防止任何头部参数（例如迭代次数或算法位）被篡改。
- **KDF 参数**：`PBKDF2-SHA256`，默认 `iterations = 600000`，每次加密重新生成 16 字节加密安全随机 `Salt` 与 12 字节随机 `Nonce`，派生 32 字节（256-bit）AES 密钥。
- **口令快速验证 (`key_check`)**：在 `meta.json` 中存放对固定字符串 `"usagesc-key-check-v1"` 加密后的短密文或 HMAC 校验摘要。新设备首次拉取数据时，只需先校验 `key_check`，口令输错立即毫秒级提示「同步口令错误」，无需盲目下载解压全部分片。

### 6.3 明文 ↔ 密文模式切换与口令轮换

- **开启 E2EE / 修改口令**：Go 引擎遍历本机所有历史月份，重新生成 `.jsonl.gz.enc` 并更新 `index.json` 与 `meta.json`，同时清理本机远端 `shards/` 下残留的旧明文 `.jsonl.gz` 文件（Git 仓库通过树替换自动移除旧文件）。
- **关闭 E2EE**：重新上传明文 `.jsonl.gz` 分片并清理 `.enc` 文件，更新 `meta.json` 为 `encryption.mode = "none"`。

---

## 7. 凭据安全存储与多设备配置

### 7.1 桌面端与无头 CLI 凭据管理

| 运行环境 | WebDAV 密码 / Git PAT / E2EE 口令存储位置 | 说明 |
| :--- | :--- | :--- |
| **桌面端 (Windows / macOS / Linux)** | 系统级凭据库（Credential Manager / Keychain / Secret Service） | 由 Tauri Rust 层通过 `keyring` 读取并在内存通过本地 IPC 注入 Go 引擎，硬盘配置文件不留明文秘密。 |
| **无头 Linux / WSL CLI** | 环境变量注入（如 `USAGESC_SYNC_TOKEN`, `USAGESC_E2EE_PASS`）或 `0600` 权限凭据文件 | 在无桌面 Keyring 服务时运行 `usagesc config set-secret` 加密/受限存储并警告文件权限。 |

### 7.2 多台设备接入方式

系统不再提供静态 Web 面板与二维码配对功能。每台新增的桌面设备或无头 Linux/WSL 服务器均在各自桌面端 **设置 -> 同步** 页面（或通过 CLI `usagesc config` / 环境变量）直接填写相同的 WebDAV / Git 仓库参数与 E2EE 口令，即可拉取既有设备分片并上传本机分片。
