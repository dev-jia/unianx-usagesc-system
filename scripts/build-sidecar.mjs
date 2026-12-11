import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const __dirname = dirname(fileURLToPath(import.meta.url))
const rootDir = resolve(__dirname, '..')
const coreDir = join(rootDir, 'core')
const binDir = join(rootDir, 'apps', 'desktop', 'src-tauri', 'binaries')

function resolveRustTriple() {
  if (process.env.TAURI_ENV_TARGET_TRIPLE) {
    return process.env.TAURI_ENV_TARGET_TRIPLE.trim()
  }
  const cargoBin = process.env.USERPROFILE
    ? join(process.env.USERPROFILE, '.cargo', 'bin', process.platform === 'win32' ? 'rustc.exe' : 'rustc')
    : 'rustc'
  for (const candidate of ['rustc', cargoBin]) {
    try {
      const out = execFileSync(candidate, ['-vV'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] })
      const line = out.split(/\r?\n/).find((l) => l.startsWith('host:'))
      if (line) {
        return line.slice('host:'.length).trim()
      }
    } catch {
      // try next candidate
    }
  }
  const key = `${process.platform}/${process.arch}`
  switch (key) {
    case 'win32/x64':
      return 'x86_64-pc-windows-msvc'
    case 'win32/arm64':
      return 'aarch64-pc-windows-msvc'
    case 'darwin/arm64':
      return 'aarch64-apple-darwin'
    case 'darwin/x64':
      return 'x86_64-apple-darwin'
    case 'linux/arm64':
      return 'aarch64-unknown-linux-gnu'
    default:
      return 'x86_64-unknown-linux-gnu'
  }
}

function resolveGoBinary() {
  if (process.env.GO_BIN && existsSync(process.env.GO_BIN)) {
    return process.env.GO_BIN
  }
  if (process.platform === 'win32') {
    const std = 'C:\\Program Files\\Go\\bin\\go.exe'
    if (existsSync(std)) return std
  }
  return 'go'
}

const triple = resolveRustTriple()
const isWin = triple.includes('windows')
const outName = `usagesc-${triple}${isWin ? '.exe' : ''}`
const outPath = join(binDir, outName)

mkdirSync(binDir, { recursive: true })

const goBin = resolveGoBinary()
const env = {
  ...process.env,
  CGO_ENABLED: '0',
}
if (!env.GOCACHE) {
  env.GOCACHE = join(rootDir, '.gocache')
}
if (!env.GOTMPDIR) {
  env.GOTMPDIR = join(rootDir, '.gotmp')
}
mkdirSync(env.GOCACHE, { recursive: true })
mkdirSync(env.GOTMPDIR, { recursive: true })

const versionPackage = 'github.com/unianx/usagesc/core/internal/api'

function resolveVersion() {
  const fromEnv = (process.env.USAGESC_VERSION ?? '').trim()
  if (fromEnv) return fromEnv
  try {
    const conf = JSON.parse(readFileSync(join(rootDir, 'apps', 'desktop', 'src-tauri', 'tauri.conf.json'), 'utf8'))
    const fromConf = typeof conf.version === 'string' ? conf.version.trim() : ''
    if (fromConf) return fromConf
  } catch {
    // 读不到配置就退回 Go 源码里的默认版本号
  }
  return ''
}

const version = resolveVersion()
const ldflags = ['-s', '-w']
if (version) {
  ldflags.push(`-X ${versionPackage}.Version=${version}`)
}

console.log(`[build-sidecar] Building ${outName} with CGO_ENABLED=0${version ? ` (version ${version})` : ''}...`)
execFileSync(goBin, ['build', '-trimpath', `-ldflags=${ldflags.join(' ')}`, '-o', outPath, './cmd/usagesc'], {
  cwd: coreDir,
  env,
  stdio: 'inherit',
})
console.log(`[build-sidecar] Ready: ${outPath}`)
