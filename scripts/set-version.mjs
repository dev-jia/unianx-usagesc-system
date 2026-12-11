// 把同一个版本号写进所有版本来源，供发布流水线在构建前调用。
// 用法：node scripts/set-version.mjs <x.y.z[-pre]>，或设置环境变量 USAGESC_VERSION。
// Go 侧的 api.Version 不在这里改，由 scripts/build-sidecar.mjs 通过 ldflags 注入。
import { readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const rootDir = resolve(__dirname, '..')

const SEMVER = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?$/

const version = (process.argv[2] ?? process.env.USAGESC_VERSION ?? '').trim()
if (!SEMVER.test(version)) {
  console.error(`[set-version] 非法版本号 ${JSON.stringify(version)}，期望 x.y.z 或 x.y.z-rc.1`)
  process.exit(1)
}

function read(relPath) {
  return readFileSync(join(rootDir, relPath), 'utf8')
}

function write(relPath, content) {
  writeFileSync(join(rootDir, relPath), content)
  console.log(`[set-version] ${relPath} -> ${version}`)
}

// JSON 文件整体回写：只用于格式固定的 npm 文件，回写结果与原文一致时不动文件。
function updateJson(relPath, mutate) {
  const raw = read(relPath)
  const data = JSON.parse(raw)
  mutate(data)
  const next = `${JSON.stringify(data, null, 2)}\n`
  if (next !== raw) write(relPath, next)
}

// 文本文件原地替换：pattern 必须有三个捕获组 (前缀)(旧版本)(后缀)。
// expected 给出时，匹配到的旧版本必须与它相等，否则说明匹配到了别的字段。
function updateText(relPath, pattern, expected) {
  const raw = read(relPath)
  const match = raw.match(pattern)
  if (!match || (expected !== undefined && match[2] !== expected)) {
    console.error(`[set-version] 未在 ${relPath} 中找到预期的版本字段`)
    process.exit(1)
  }
  if (match[2] === version) return
  write(relPath, raw.replace(pattern, `$1${version}$3`))
}

// Tauri 应用版本（原地替换顶层 version，避免重排整个 JSON）
const tauriConf = 'apps/desktop/src-tauri/tauri.conf.json'
const tauriVersion = JSON.parse(read(tauriConf)).version
if (typeof tauriVersion !== 'string') {
  console.error(`[set-version] ${tauriConf} 缺少顶层 version 字段`)
  process.exit(1)
}
updateText(tauriConf, /^(\s*"version"\s*:\s*")([^"]+)(")/m, tauriVersion)

// Rust 包版本
updateText('apps/desktop/src-tauri/Cargo.toml', /^(\[package\][^[]*?^version = ")([^"]+)(")/m)
updateText(
  'apps/desktop/src-tauri/Cargo.lock',
  /^(\[\[package\]\]\r?\nname = "usagesc-desktop"\r?\nversion = ")([^"]+)(")/m,
)

// npm 包版本（含 lock 的根条目，保持与 npm ci 的校验一致）
for (const app of ['apps/web', 'apps/desktop']) {
  updateJson(`${app}/package.json`, (data) => {
    data.version = version
  })
  updateJson(`${app}/package-lock.json`, (data) => {
    data.version = version
    if (data.packages?.['']) {
      data.packages[''].version = version
    }
  })
}

console.log(`[set-version] 完成，版本 ${version}`)
