import type {GlobalThemeOverrides} from 'naive-ui'

/**
 * 皮肤系统单一事实源。
 * 结构: tone(5 色系) × mode(深/浅) → 10 套预设 + custom(自定义主色)。
 * 所有颜色以 hex 与 rgb 三元组两种 CSS 变量下发:
 *   - hex 变量(--tl-primary 等) 供组件 scoped style / box-shadow / accent-color 直读;
 *   - rgb 三元组变量(--tl-primary-rgb 等) 供 tailwind 用 <alpha-value> 生成透明度修饰符。
 */

export type SkinMode = 'dark' | 'light'
export type ToneId = 'blue' | 'emerald' | 'amber' | 'rose' | 'slate'

/** 一套完整皮肤调色板(hex)。text2 供 Naive textColor2 使用。 */
export interface SkinPalette {
  primary: string
  primaryHover: string
  primaryPressed: string
  accent: string
  violet: string
  bg: string
  panel: string
  raised: string
  line: string
  text: string
  text2: string
  textSub: string
  textDim: string
  success: string
  warn: string
  danger: string
  info: string
  /** Naive hover 底色 / 一般 hover 层 */
  hover: string
  inputDisabled: string
  /** 叠加/轨道底色三元组源色(hex), 供 --tl-overlay 使用 */
  overlay: string
  /** 主色渐变块上的前景字形色(按主色明度自动选深/浅, 保证各皮肤可读) */
  iconFg: string
}

export interface SkinMeta {
  id: string
  name: string
  /** 色系: 预设 5 色系 / 自定义 / 命名皮肤(经典主题, 整包结构色) */
  tone: ToneId | 'custom' | 'named'
  toneName: string
  mode: SkinMode
}

const FONT =
  "'PingFang SC', 'Microsoft YaHei', system-ui, -apple-system, sans-serif"

/* ---------- 模式结构色与功能色(与 tone 无关) ---------- */
interface ModeColors {
  bg: string
  panel: string
  raised: string
  line: string
  text: string
  text2: string
  textSub: string
  textDim: string
  success: string
  warn: string
  danger: string
  info: string
  hover: string
  inputDisabled: string
  overlay: string
}

const MODE_COLORS: Record<SkinMode, ModeColors> = {
  dark: {
    bg: '#0B0F14',
    panel: '#121822',
    raised: '#1A2230',
    line: '#232D3F',
    text: '#E5EAF3',
    text2: '#C9D1DF',
    textSub: '#8B95A7',
    textDim: '#5B6472',
    success: '#34D399',
    warn: '#FBBF24',
    danger: '#F87171',
    info: '#60A5FA',
    hover: '#1E293B',
    inputDisabled: '#0D1319',
    overlay: '#000000'
  },
  light: {
    bg: '#F3F6FA',
    panel: '#FFFFFF',
    raised: '#E9EEF4',
    line: '#D5DEE8',
    text: '#1F2A3A',
    text2: '#3B4759',
    textSub: '#55627A',
    textDim: '#8A96A9',
    success: '#0E9F6E',
    warn: '#C7740A',
    danger: '#D63C3C',
    info: '#1E7BE0',
    hover: 'rgba(17,26,42,0.07)',
    inputDisabled: '#F0F3F7',
    overlay: '#1F2A3A'
  }
}

/* ---------- tone 主色系(每套含深/浅主色, 保证对比度) ---------- */
interface ToneModeColors {
  primary: string
  primaryHover: string
  primaryPressed: string
  accent: string
  violet: string
}

interface ToneColors {
  name: string
  dark: ToneModeColors
  light: ToneModeColors
}

const TONE_COLORS: Record<ToneId, ToneColors> = {
  blue: {
    name: '蓝紫',
    dark: {primary: '#3D8BFF', primaryHover: '#5C9EFF', primaryPressed: '#2E74E0', accent: '#2DD4BF', violet: '#7C5CFF'},
    light: {primary: '#1D6FE0', primaryHover: '#3D8BFF', primaryPressed: '#1A5BC0', accent: '#0E9384', violet: '#6A4BE8'}
  },
  emerald: {
    name: '翡翠',
    dark: {primary: '#10B981', primaryHover: '#34D399', primaryPressed: '#0E9F6E', accent: '#2DD4BF', violet: '#0EA5E9'},
    light: {primary: '#0E9F6E', primaryHover: '#10B981', primaryPressed: '#0B8A5F', accent: '#0D9488', violet: '#0E7FC0'}
  },
  amber: {
    name: '暖橙',
    dark: {primary: '#F97316', primaryHover: '#FB923C', primaryPressed: '#EA580C', accent: '#FBBF24', violet: '#F59E0B'},
    light: {primary: '#CF5E0F', primaryHover: '#F97316', primaryPressed: '#B4500A', accent: '#D97706', violet: '#C08A0B'}
  },
  rose: {
    name: '樱粉',
    dark: {primary: '#EC4899', primaryHover: '#F472B6', primaryPressed: '#DB2777', accent: '#F43F5E', violet: '#A855F7'},
    light: {primary: '#D23D88', primaryHover: '#EC4899', primaryPressed: '#BC2E76', accent: '#E11D48', violet: '#8B3FF0'}
  },
  slate: {
    name: '极简灰',
    dark: {primary: '#64748B', primaryHover: '#8496AC', primaryPressed: '#526175', accent: '#94A3B8', violet: '#475569'},
    light: {primary: '#48566B', primaryHover: '#64748B', primaryPressed: '#374258', accent: '#64748B', violet: '#3E4C63'}
  }
}

export const TONE_NAMES: Record<ToneId, string> = Object.fromEntries(
  (Object.keys(TONE_COLORS) as ToneId[]).map((k) => [k, TONE_COLORS[k].name])
) as Record<ToneId, string>

/** 依据主色/辅色平均亮度选择图标前景字形色: 亮底用深字, 暗底/浅色模式用白字。 */
function pickIconFg(primary: string, violet: string, mode: SkinMode): string {
  if (mode === 'light') return '#FFFFFF'
  const avgChannel = (hex: string) => {
    const m = hex.replace('#', '').match(/[0-9a-fA-F]{2}/g)
    return m ? (m.reduce((s, x) => s + parseInt(x, 16), 0) / m.length) : 0
  }
  const avg = (avgChannel(primary) + avgChannel(violet)) / 2
  return avg > 140 ? '#0B0F14' : '#FFFFFF'
}

/** 由 tone + mode 组合成完整调色板。 */
export function buildPalette(tone: ToneId, mode: SkinMode): SkinPalette {
  const m = MODE_COLORS[mode]
  const t = TONE_COLORS[tone][mode]
  return {
    ...m,
    primary: t.primary,
    primaryHover: t.primaryHover,
    primaryPressed: t.primaryPressed,
    accent: t.accent,
    violet: t.violet,
    iconFg: pickIconFg(t.primary, t.violet, mode)
  }
}

/** 自定义主色: 结构色取模式默认, 主色用所选颜色, hover/pressed 做简单亮暗换算。 */
export function buildCustomPalette(color: string, mode: SkinMode): SkinPalette {
  const base = buildPalette('blue', mode)
  const hover = shade(color, mode === 'dark' ? 16 : -12)
  const pressed = shade(color, mode === 'dark' ? -14 : 12)
  const violet = base.violet
  return {...base, primary: color, primaryHover: hover, primaryPressed: pressed, iconFg: pickIconFg(color, violet, mode)}
}

function shade(hex: string, pct: number): string {
  const h = hex.replace('#', '')
  if (!/^[0-9a-fA-F]{6}$/.test(h)) return hex
  const n = parseInt(h, 16)
  const amt = Math.round(2.55 * Math.abs(pct))
  const clamp = (v: number) => Math.max(0, Math.min(255, v))
  const f = (v: number) => {
    if (pct >= 0) return clamp(v + amt)
    return clamp(v - amt)
  }
  const r = f(n >> 16)
  const g = f((n >> 8) & 0xff)
  const b = f(n & 0xff)
  return `#${((r << 16) | (g << 8) | b).toString(16).padStart(6, '0')}`
}

/* ---------- 预设皮肤清单 ---------- */
export const TONE_ORDER: ToneId[] = ['blue', 'emerald', 'amber', 'rose', 'slate']
export const MODE_ORDER: SkinMode[] = ['dark', 'light']

export const SKIN_PRESETS: SkinMeta[] = TONE_ORDER.flatMap((tone) =>
  MODE_ORDER.map((mode) => ({
    id: `${tone}-${mode}`,
    name: `${TONE_COLORS[tone].name} · ${mode === 'dark' ? '深' : '浅'}`,
    tone,
    toneName: TONE_COLORS[tone].name,
    mode
  }))
)

export const CUSTOM_SKIN_ID = 'custom'

/* ---------- 命名皮肤: 整包结构色, 不受 tone × mode 约束 ---------- */
/**
 * 有些经典配色(如 One Dark)的结构色本身带色相, 无法由「深/浅模式」推导,
 * 因此单列一套完整调色板; 命名皮肤只追加, 不影响 tone × mode 预设与老配置。
 */
const NAMED_SKIN_PALETTES: Record<string, SkinPalette> = {
  'one-dark': {
    primary: '#61AFEF',
    primaryHover: shade('#61AFEF', 12),
    primaryPressed: shade('#61AFEF', -12),
    accent: '#56B6C2',
    violet: '#C678DD',
    bg: '#282C34',
    panel: '#21252B',
    raised: '#2C313A',
    line: '#3E4451',
    text: '#ABB2BF',
    text2: '#C8CCD4',
    textSub: '#9DA5B4',
    textDim: '#5C6370',
    success: '#98C379',
    warn: '#E5C07B',
    danger: '#E06C75',
    info: '#61AFEF',
    hover: '#323842',
    inputDisabled: '#24282F',
    overlay: '#000000',
    iconFg: pickIconFg('#61AFEF', '#C678DD', 'dark')
  }
}

export const NAMED_SKINS: SkinMeta[] = [
  {id: 'one-dark', name: 'One Dark', tone: 'named', toneName: '经典主题', mode: 'dark'}
]

/** 全部可选皮肤(预设 + 命名), 菜单与持久化解析统一用它。 */
export const ALL_SKIN_PRESETS: SkinMeta[] = [...SKIN_PRESETS, ...NAMED_SKINS]

/** 命名皮肤的完整调色板; 非命名皮肤返回 undefined。 */
export function namedSkinPalette(id: string): SkinPalette | undefined {
  return NAMED_SKIN_PALETTES[id]
}

export function isCustomSkin(id: string): boolean {
  return id === CUSTOM_SKIN_ID
}

/* ---------- hex -> rgb 三元组 ---------- */
export function hexToTriplet(hex: string): string {
  const h = hex.replace('#', '')
  if (/^[0-9a-fA-F]{6}$/.test(h)) {
    const n = parseInt(h, 16)
    return `${n >> 16} ${(n >> 8) & 0xff} ${n & 0xff}`
  }
  // 兼容 'rgba(r,g,b,a)' / 其它颜色输入: 近似提取
  const m = hex.match(/(\d+)[,\s]+(\d+)[,\s]+(\d+)/)
  return m ? `${m[1]} ${m[2]} ${m[3]}` : '0 0 0'
}

/** 生成整包 CSS 变量(hex + rgb 三元组), 写入 html 根生效。 */
export function paletteToCssVars(p: SkinPalette): Record<string, string> {
  const keys: (keyof SkinPalette)[] = [
    'bg', 'panel', 'raised', 'line',
    'primary', 'accent', 'violet',
    'success', 'warn', 'danger', 'info',
    'text', 'text2', 'textSub', 'textDim', 'iconFg'
  ]
  const vars: Record<string, string> = {}
  for (const k of keys) {
    const hex = p[k]
    const short =
      k === 'iconFg' ? 'icon-fg' :
        k === 'text2' ? 'text-2' :
          k === 'textSub' ? 'text-sub' :
            k === 'textDim' ? 'text-dim' :
              k === 'text' ? 'text-main' : k
    // 兼容直读变量: --tl-bg / --tl-text-sub / --tl-text-dim / --tl-text-main / --tl-primary ...
    vars[`--tl-${short}`] = hex
    vars[`--tl-${short}-rgb`] = hexToTriplet(hex)
  }
  // --tl-text 与 --tl-text-main 同值(body 文本使用)
  vars['--tl-text'] = p.text
  vars['--tl-text-rgb'] = hexToTriplet(p.text)
  // 叠加/轨道底色
  vars['--tl-overlay'] = p.overlay
  vars['--tl-overlay-rgb'] = hexToTriplet(p.overlay)
  // 输入控件统一边框(与 Naive Input 主题覆盖同源): 原生 input/select 用 .tl-input 读取,
  // 常态/悬停/聚焦/光晕全部随当前皮肤调色板生成, 切皮肤不会失真。
  const bgDark = isDarkColor(p.bg)
  vars['--tl-input-border'] = withAlpha(p.textSub, 0.35)
  vars['--tl-input-border-hover'] = withAlpha(p.textSub, 0.6)
  vars['--tl-input-bg'] = bgDark ? p.panel : p.raised
  vars['--tl-input-ring'] = withAlpha(p.primary, 0.18)
  return vars
}

/** 按 hex 颜色 perceived luminance 判断明暗(用于由调色板反推当前模式)。 */
function isDarkColor(hex: string): boolean {
  const m = hex.replace('#', '').match(/[0-9a-fA-F]{2}/g)
  if (!m || m.length < 3) return true
  const [r, g, b] = m.map((x) => parseInt(x, 16))
  return (0.299 * r + 0.587 * g + 0.114 * b) < 140
}

/** 将皮肤应用到 document.documentElement(确保 Teleport 弹层同样继承)。 */
export function applySkinCssVars(p: SkinPalette) {
  const vars = paletteToCssVars(p)
  const el = document.documentElement
  for (const [k, v] of Object.entries(vars)) {
    el.style.setProperty(k, v)
  }
}

/** 把 hex 转成带透明度的 rgba 字符串(用于 naive 的淡色激活层)。 */
function withAlpha(hex: string, alpha: number): string {
  const m = hex.replace('#', '').match(/[0-9a-fA-F]{2}/g)
  if (!m || m.length < 3) return hex
  const [r, g, b] = m.map((x) => parseInt(x, 16))
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}

/* ---------- Naive UI 主题覆盖 ---------- */
export function buildNaiveOverrides(mode: SkinMode, p: SkinPalette): GlobalThemeOverrides {
  const dark = mode === 'dark'
  const surface = dark ? p.raised : p.panel
  // 输入类控件统一边框(输入框/数字框/下拉框/自动完成一致): 常态淡边框可见, hover/focus 逐级加深。
  const fieldBorder = `1px solid ${withAlpha(p.textSub, 0.35)}`
  const fieldBorderHover = `1px solid ${withAlpha(p.textSub, 0.6)}`
  const fieldFocusRing = `0 0 0 2px ${withAlpha(p.primary, 0.18)}`
  return {
    common: {
      primaryColor: p.primary,
      primaryColorHover: p.primaryHover,
      primaryColorPressed: p.primaryPressed,
      primaryColorSuppl: p.primaryPressed,
      successColor: p.success,
      warningColor: p.warn,
      errorColor: p.danger,
      infoColor: p.info,
      borderRadius: '4px',
      fontSize: '13px',
      fontFamily: FONT,
      bodyColor: p.bg,
      cardColor: surface,
      modalColor: surface,
      popoverColor: surface,
      tableColor: 'transparent',
      tableHeaderColor: dark ? p.panel : p.raised,
      inputColor: dark ? p.panel : p.raised,
      inputColorDisabled: p.inputDisabled,
      actionColor: dark ? p.panel : p.raised,
      hoverColor: p.hover,
      dividerColor: p.line,
      borderColor: p.line,
      textColorBase: p.text,
      textColor1: p.text,
      textColor2: p.text2,
      textColor3: p.textSub
    },
    // 输入框默认加淡边框(2026-12-19 需求): 比悬停态更淡, 一眼能看出是可输入区域;
    // hover/focus 逐级加深, 颜色全部来自当前皮肤调色板, 切皮肤不会失真。
    Input: {
      border: fieldBorder,
      borderHover: fieldBorderHover,
      borderFocus: `1px solid ${p.primary}`,
      boxShadowFocus: fieldFocusRing
    },
    InputNumber: {
      border: fieldBorder,
      borderHover: fieldBorderHover,
      borderFocus: `1px solid ${p.primary}`,
      boxShadowFocus: fieldFocusRing
    },
    // 下拉/自动完成/级联选择的边框由 InternalSelection 主题决定:
    // Naive 暗色默认 border 为透明(#0000), 导致所有 n-select 无边框; 这里与 Input 统一。
    InternalSelection: {
      border: fieldBorder,
      borderHover: fieldBorderHover,
      borderActive: fieldBorderHover,
      borderFocus: `1px solid ${p.primary}`,
      boxShadowHover: 'none',
      boxShadowActive: fieldFocusRing,
      boxShadowFocus: fieldFocusRing
    },
    Tree: {
      nodeTextColor: p.text,
      nodeTextColorHover: p.text,
      nodeTextColorActive: dark ? '#FFFFFF' : p.text,
      nodeColorHover: p.hover,
      nodeColorActive: withAlpha(p.primary, dark ? 0.14 : 0.16),
      arrowColor: p.textSub
    },
    DataTable: {
      thColor: p.panel,
      tdColor: 'transparent',
      tdColorHover: p.hover,
      thTextColor: p.textSub,
      tdTextColor: p.text,
      borderColor: p.line
    },
    Tabs: {
      tabTextColor: p.textSub,
      tabTextColorActive: p.text,
      tabTextColorHover: p.text,
      tabBorderColor: p.line
    },
    Split: {
      resizableTriggerColor: p.line
    },
    Tooltip: {
      color: dark ? p.raised : p.panel
    },
    Dialog: {
      color: dark ? p.raised : p.panel
    }
  } as GlobalThemeOverrides
}
