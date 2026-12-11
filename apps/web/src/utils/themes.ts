export type ColorPalette = 'vercel' | 'paper' | 'slate' | 'terminal' | 'midnight' | 'braun'
export type ThemePreference = 'light' | 'dark' | 'system'
export type ResolvedThemeMode = 'light' | 'dark'

export interface ThemeColors {
  canvas: string
  surface: string
  subtle: string
  hover: string
  active: string
  border: string
  borderSubtle: string
  textPrimary: string
  textSecondary: string
  textMuted: string
  textInverse: string
  accent: string
  accentBg: string
  emerald: string
  amber: string
  red: string
  heat: [string, string, string, string, string]
  series: [string, string, string, string, string]
}

export const PALETTES: Array<{ id: ColorPalette; label: string }> = [
  { id: 'vercel', label: 'Vercel' },
  { id: 'paper', label: 'Paper' },
  { id: 'slate', label: 'Slate' },
  { id: 'terminal', label: 'Terminal' },
  { id: 'midnight', label: 'Midnight' },
  { id: 'braun', label: 'Braun' },
]

export const VALID_PALETTES = new Set<ColorPalette>(PALETTES.map((p) => p.id))

export const THEME_COLORS: Record<ColorPalette, Record<ResolvedThemeMode, ThemeColors>> = {
  vercel: {
    light: {
      canvas: '#fafafa',
      surface: '#ffffff',
      subtle: '#f2f2f2',
      hover: '#ebebeb',
      active: '#e6e6e6',
      border: '#eaeaea',
      borderSubtle: '#00000014',
      textPrimary: '#171717',
      textSecondary: '#666666',
      textMuted: '#8f8f8f',
      textInverse: '#ffffff',
      accent: '#0070f3',
      accentBg: '#0070f314',
      emerald: '#17a34a',
      amber: '#d97706',
      red: '#e5484d',
      heat: ['#f2f2f2', '#d4d4d4', '#a3a3a3', '#525252', '#171717'],
      series: ['#171717', '#0070f3', '#17a34a', '#d97706', '#8f8f8f'],
    },
    dark: {
      canvas: '#000000',
      surface: '#0a0a0a',
      subtle: '#1a1a1a',
      hover: '#1f1f1f',
      active: '#292929',
      border: '#2e2e2e',
      borderSubtle: '#ffffff24',
      textPrimary: '#ededed',
      textSecondary: '#a1a1a1',
      textMuted: '#666666',
      textInverse: '#0a0a0a',
      accent: '#3291ff',
      accentBg: '#3291ff24',
      emerald: '#45a557',
      amber: '#f5a623',
      red: '#ff6166',
      heat: ['#161616', '#333333', '#5c5c5c', '#999999', '#ededed'],
      series: ['#ededed', '#3291ff', '#45a557', '#f5a623', '#666666'],
    },
  },
  paper: {
    light: {
      canvas: '#f5f2eb',
      surface: '#fcfbf8',
      subtle: '#ede8de',
      hover: '#e5dfd3',
      active: '#dbd3c4',
      border: '#e2dacb',
      borderSubtle: '#2d24181a',
      textPrimary: '#1f1d1a',
      textSecondary: '#635d53',
      textMuted: '#948d81',
      textInverse: '#fcfbf8',
      accent: '#c96442',
      accentBg: '#c964421a',
      emerald: '#3d7a5a',
      amber: '#c27803',
      red: '#c43e3e',
      heat: ['#ede8de', '#e8c4b4', '#dc967a', '#c96442', '#8f3b20'],
      series: ['#c96442', '#2f6f6d', '#b8862d', '#6a5d8f', '#4b7a57'],
    },
    dark: {
      canvas: '#161412',
      surface: '#1e1b18',
      subtle: '#282420',
      hover: '#322d28',
      active: '#3d3731',
      border: '#35302a',
      borderSubtle: '#f5ecde1c',
      textPrimary: '#f2ede4',
      textSecondary: '#aba396',
      textMuted: '#756e63',
      textInverse: '#1e1b18',
      accent: '#e07a56',
      accentBg: '#e07a5626',
      emerald: '#5ba37a',
      amber: '#e5a93b',
      red: '#e56b6b',
      heat: ['#26221e', '#4d2e22', '#7c432d', '#b55e3f', '#e88b68'],
      series: ['#e07a56', '#4da6a3', '#d9a74a', '#9b8cc4', '#6aa378'],
    },
  },
  slate: {
    light: {
      canvas: '#f4f6f9',
      surface: '#ffffff',
      subtle: '#eceff4',
      hover: '#e2e7f0',
      active: '#d5dce8',
      border: '#dfe4ee',
      borderSubtle: '#0f172a17',
      textPrimary: '#0f172a',
      textSecondary: '#526075',
      textMuted: '#8896ab',
      textInverse: '#ffffff',
      accent: '#5e6ad2',
      accentBg: '#5e6ad21a',
      emerald: '#16a34a',
      amber: '#d97706',
      red: '#e11d48',
      heat: ['#eceff4', '#c9cef2', '#96a0e6', '#5e6ad2', '#3a439b'],
      series: ['#5e6ad2', '#0ea5e9', '#10b981', '#8b5cf6', '#f59e0b'],
    },
    dark: {
      canvas: '#0d0f14',
      surface: '#141720',
      subtle: '#1c202c',
      hover: '#242938',
      active: '#2e3446',
      border: '#282e3f',
      borderSubtle: '#e2e8f01c',
      textPrimary: '#edf0f7',
      textSecondary: '#94a0b8',
      textMuted: '#5f6b82',
      textInverse: '#141720',
      accent: '#7e8af2',
      accentBg: '#7e8af229',
      emerald: '#34d399',
      amber: '#fbbf24',
      red: '#fb7185',
      heat: ['#1b1f2b', '#2b325c', '#434e94', '#6370d4', '#9ca6ff'],
      series: ['#7e8af2', '#38bdf8', '#34d399', '#a78bfa', '#fbbf24'],
    },
  },
  terminal: {
    light: {
      canvas: '#f5f7f6',
      surface: '#ffffff',
      subtle: '#ecf0ee',
      hover: '#e2e8e5',
      active: '#d6dfda',
      border: '#dce3df',
      borderSubtle: '#10201817',
      textPrimary: '#111a16',
      textSecondary: '#52635b',
      textMuted: '#87978f',
      textInverse: '#ffffff',
      accent: '#0e9f6e',
      accentBg: '#0e9f6e1a',
      emerald: '#0e9f6e',
      amber: '#d97706',
      red: '#dc2626',
      heat: ['#ecf0ee', '#a7e3cb', '#5bc49b', '#16986a', '#0a5c3f'],
      series: ['#0e9f6e', '#0284c7', '#ca8a04', '#0d9488', '#7c3aed'],
    },
    dark: {
      canvas: '#0b0e0d',
      surface: '#121715',
      subtle: '#1a211e',
      hover: '#222b27',
      active: '#2b3631',
      border: '#25302b',
      borderSubtle: '#e2f2ea1c',
      textPrimary: '#e8f0ec',
      textSecondary: '#8fa399',
      textMuted: '#5b6e65',
      textInverse: '#121715',
      accent: '#34d399',
      accentBg: '#34d39924',
      emerald: '#34d399',
      amber: '#f59e0b',
      red: '#f87171',
      heat: ['#19201d', '#134232', '#1a6e51', '#24a879', '#4fe3ad'],
      series: ['#34d399', '#38bdf8', '#facc15', '#2dd4bf', '#a78bfa'],
    },
  },
  midnight: {
    light: {
      canvas: '#eceff4',
      surface: '#f7f9fc',
      subtle: '#e3e8f0',
      hover: '#d8e0ec',
      active: '#cbd5e4',
      border: '#d3dce8',
      borderSubtle: '#2e34401c',
      textPrimary: '#242936',
      textSecondary: '#566178',
      textMuted: '#8792a8',
      textInverse: '#f7f9fc',
      accent: '#3b7dd8',
      accentBg: '#3b7dd81c',
      emerald: '#4d9375',
      amber: '#c98a3a',
      red: '#c85a66',
      heat: ['#e3e8f0', '#bad3ea', '#82b2df', '#498ac9', '#2b5b8e'],
      series: ['#3b7dd8', '#4b9b9c', '#8e6ec8', '#529972', '#cc8b45'],
    },
    dark: {
      canvas: '#1a1e29',
      surface: '#222736',
      subtle: '#2b3144',
      hover: '#333a50',
      active: '#3d455e',
      border: '#353d54',
      borderSubtle: '#d8dee91c',
      textPrimary: '#dde4f0',
      textSecondary: '#97a3bd',
      textMuted: '#67738e',
      textInverse: '#222736',
      accent: '#7aa2f7',
      accentBg: '#7aa2f729',
      emerald: '#73c991',
      amber: '#e0af68',
      red: '#f7768e',
      heat: ['#2a3042', '#334a6b', '#456b9b', '#5e92cc', '#89c4f4'],
      series: ['#7aa2f7', '#7dcfff', '#bb9af7', '#73daca', '#e0af68'],
    },
  },
  braun: {
    light: {
      canvas: '#f2f2f0',
      surface: '#fafaf9',
      subtle: '#e8e8e5',
      hover: '#dfdfdb',
      active: '#d4d4cf',
      border: '#dcdcd7',
      borderSubtle: '#1414121a',
      textPrimary: '#141413',
      textSecondary: '#5e5e5a',
      textMuted: '#91918c',
      textInverse: '#fafaf9',
      accent: '#ea580c',
      accentBg: '#ea580c1a',
      emerald: '#15803d',
      amber: '#d97706',
      red: '#dc2626',
      heat: ['#e8e8e5', '#f5c7ad', '#f2996b', '#ea580c', '#9a3412'],
      series: ['#141413', '#ea580c', '#2563eb', '#6b7280', '#0f766e'],
    },
    dark: {
      canvas: '#111110',
      surface: '#191918',
      subtle: '#232321',
      hover: '#2c2c2a',
      active: '#363633',
      border: '#2e2e2b',
      borderSubtle: '#f4f4f01f',
      textPrimary: '#f2f2ee',
      textSecondary: '#9e9e98',
      textMuted: '#6b6b66',
      textInverse: '#191918',
      accent: '#ff6b2b',
      accentBg: '#ff6b2b26',
      emerald: '#4ade80',
      amber: '#facc15',
      red: '#f87171',
      heat: ['#222220', '#522b18', '#8a401b', '#cc561e', '#ff7a3d'],
      series: ['#f2f2ee', '#ff6b2b', '#60a5fa', '#8a8a84', '#2dd4bf'],
    },
  },
}

export const THEME_STORAGE_KEY = 'usagesc_theme'
export const PALETTE_STORAGE_KEY = 'usagesc_palette'

export function parseThemePreference(raw: string | null | undefined): ThemePreference {
  if (raw === 'light' || raw === 'dark' || raw === 'system') return raw
  return 'system'
}

export function parseColorPalette(raw: string | null | undefined): ColorPalette {
  if (raw && VALID_PALETTES.has(raw as ColorPalette)) return raw as ColorPalette
  return 'vercel'
}

export function resolveThemeMode(pref: ThemePreference): ResolvedThemeMode {
  if (pref === 'light' || pref === 'dark') return pref
  if (typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches) {
    return 'dark'
  }
  return 'light'
}

export function readStoredThemePrefs(): {
  preference: ThemePreference
  resolved: ResolvedThemeMode
  palette: ColorPalette
} {
  let rawTheme: string | null = null
  let rawPalette: string | null = null
  try {
    rawTheme = localStorage.getItem(THEME_STORAGE_KEY)
    rawPalette = localStorage.getItem(PALETTE_STORAGE_KEY)
  } catch {
    // ignore storage failures
  }
  const preference = parseThemePreference(rawTheme)
  const palette = parseColorPalette(rawPalette)
  return {
    preference,
    resolved: resolveThemeMode(preference),
    palette,
  }
}
