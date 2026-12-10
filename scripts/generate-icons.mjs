import { mkdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { deflateSync } from 'node:zlib'

const __dirname = dirname(fileURLToPath(import.meta.url))
const iconsDir = resolve(__dirname, '..', 'apps', 'desktop', 'src-tauri', 'icons')
mkdirSync(iconsDir, { recursive: true })

// Minimal CRC32 table for valid PNG chunks
const crcTable = new Uint32Array(256)
for (let i = 0; i < 256; i++) {
  let c = i
  for (let k = 0; k < 8; k++) {
    c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
  }
  crcTable[i] = c >>> 0
}

function crc32(buf) {
  let c = 0xffffffff
  for (let i = 0; i < buf.length; i++) {
    c = crcTable[(c ^ buf[i]) & 0xff] ^ (c >>> 8)
  }
  return (c ^ 0xffffffff) >>> 0
}

function pngChunk(type, data) {
  const len = Buffer.alloc(4)
  len.writeUInt32BE(data.length, 0)
  const typeBuf = Buffer.from(type, 'ascii')
  const crcBuf = Buffer.alloc(4)
  crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBuf, data])), 0)
  return Buffer.concat([len, typeBuf, data, crcBuf])
}

function encodePNG(width, height, rgba) {
  const raw = Buffer.alloc(height * (1 + width * 4))
  for (let y = 0; y < height; y++) {
    const rowOff = y * (1 + width * 4)
    raw[rowOff] = 0 // filter type 0
    rgba.copy(raw, rowOff + 1, y * width * 4, (y + 1) * width * 4)
  }

  const ihdr = Buffer.alloc(13)
  ihdr.writeUInt32BE(width, 0)
  ihdr.writeUInt32BE(height, 4)
  ihdr[8] = 8 // bit depth
  ihdr[9] = 6 // RGBA
  ihdr[10] = 0
  ihdr[11] = 0
  ihdr[12] = 0

  const idat = deflateSync(raw, { level: 9 })
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    pngChunk('IHDR', ihdr),
    pngChunk('IDAT', idat),
    pngChunk('IEND', Buffer.alloc(0)),
  ])
}

/**
 * Draws a crisp monochrome Vercel-style glyph: rounded #171717 square
 * containing three clean ascending usage telemetry bars in #EDEDED + #0070F3 dot.
 */
function renderAppIconRGBA(size, transparentBg = false) {
  const buf = Buffer.alloc(size * size * 4)
  const r = size * 0.22
  const inset = size * 0.04

  const setPx = (x, y, red, green, blue, alpha) => {
    const i = (y * size + x) * 4
    buf[i] = red
    buf[i + 1] = green
    buf[i + 2] = blue
    buf[i + 3] = alpha
  }

  const insideRoundedRect = (px, py, x0, y0, x1, y1, rad) => {
    const cx = Math.max(x0 + rad, Math.min(x1 - rad, px))
    const cy = Math.max(y0 + rad, Math.min(y1 - rad, py))
    const dx = px - cx
    const dy = py - cy
    return dx * dx + dy * dy <= rad * rad
  }

  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const px = x + 0.5
      const py = y + 0.5
      if (!transparentBg) {
        const inTile = insideRoundedRect(px, py, inset, inset, size - inset, size - inset, r)
        if (!inTile) {
          setPx(x, y, 0, 0, 0, 0)
          continue
        }
        setPx(x, y, 23, 23, 23, 255)
      } else {
        setPx(x, y, 0, 0, 0, 0)
      }

      // Three crisp vertical bars representing telemetry metrics
      const bar1 = px >= size * 0.24 && px <= size * 0.36 && py >= size * 0.5 && py <= size * 0.76
      const bar2 = px >= size * 0.44 && px <= size * 0.56 && py >= size * 0.36 && py <= size * 0.76
      const bar3 = px >= size * 0.64 && px <= size * 0.76 && py >= size * 0.24 && py <= size * 0.76
      if (bar1 || bar2 || bar3) {
        if (transparentBg) {
          setPx(x, y, 237, 237, 237, 255)
        } else {
          setPx(x, y, 237, 237, 237, 255)
        }
      }

      // Tiny Vercel blue pulse dot above bar 1
      const dx = px - size * 0.3
      const dy = py - size * 0.34
      if (dx * dx + dy * dy <= (size * 0.055) ** 2) {
        setPx(x, y, 0, 112, 243, 255)
      }
    }
  }
  return buf
}

function encodeICO(pngEntries) {
  const count = pngEntries.length
  const header = Buffer.alloc(6 + count * 16)
  header.writeUInt16LE(0, 0)
  header.writeUInt16LE(1, 2) // icon type
  header.writeUInt16LE(count, 4)

  let offset = header.length
  for (let i = 0; i < count; i++) {
    const { size, png } = pngEntries[i]
    const dir = 6 + i * 16
    header[dir] = size >= 256 ? 0 : size
    header[dir + 1] = size >= 256 ? 0 : size
    header[dir + 2] = 0
    header[dir + 3] = 0
    header.writeUInt16LE(1, dir + 4)
    header.writeUInt16LE(32, dir + 6)
    header.writeUInt32LE(png.length, dir + 8)
    header.writeUInt32LE(offset, dir + 12)
    offset += png.length
  }
  return Buffer.concat([header, ...pngEntries.map((e) => e.png)])
}

const p16 = encodePNG(16, 16, renderAppIconRGBA(16))
const p32 = encodePNG(32, 32, renderAppIconRGBA(32))
const p128 = encodePNG(128, 128, renderAppIconRGBA(128))
const p256 = encodePNG(256, 256, renderAppIconRGBA(256))
const tray = encodePNG(32, 32, renderAppIconRGBA(32))

writeFileSync(join(iconsDir, '32x32.png'), p32)
writeFileSync(join(iconsDir, '128x128.png'), p128)
writeFileSync(join(iconsDir, '128x128@2x.png'), p256)
writeFileSync(join(iconsDir, 'icon.png'), p256)
writeFileSync(join(iconsDir, 'tray.png'), tray)
writeFileSync(
  join(iconsDir, 'icon.ico'),
  encodeICO([
    { size: 16, png: p16 },
    { size: 32, png: p32 },
    { size: 128, png: p128 },
    { size: 256, png: p256 },
  ]),
)

console.log(`[generate-icons] Wrote PNG + ICO assets to ${iconsDir}`)
