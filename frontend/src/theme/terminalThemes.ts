import type {ITheme} from '@xterm/xterm'

/**
 * SSH 终端配色方案: 独立于应用皮肤(项目规则: SSH 界面不跟随主题皮肤)。
 * ansi 用于 xterm 前景/背景/ANSI 16 色; ui 六色下发为 --tl-term-* 变量,
 * 供查找条、候选浮层等终端内元素同步换色。
 */
export interface TerminalThemePreset {
  id: string
  name: string
  ansi: ITheme
  ui: {
    bg: string
    panel: string
    border: string
    text: string
    dim: string
    accent: string
  }
}

export const TERMINAL_THEMES: TerminalThemePreset[] = [
  {
    id: 'termlink',
    name: 'TermLink（默认青）',
    ansi: {
      background: '#070A0E', foreground: '#DCE3EF', cursor: '#2DD4BF', cursorAccent: '#070A0E',
      selectionBackground: '#3D8BFF55',
      black: '#1B2431', red: '#F87171', green: '#34D399', yellow: '#FBBF24',
      blue: '#60A5FA', magenta: '#C084FC', cyan: '#2DD4BF', white: '#DCE3EF',
      brightBlack: '#475569', brightRed: '#FCA5A5', brightGreen: '#6EE7B7', brightYellow: '#FDE68A',
      brightBlue: '#93C5FD', brightMagenta: '#D8B4FE', brightCyan: '#5EEAD4', brightWhite: '#F8FAFC'
    },
    ui: {bg: '#070A0E', panel: '#0E1622', border: '#24324A', text: '#DCE3EF', dim: '#8492A6', accent: '#2DD4BF'}
  },
  {
    id: 'one-dark',
    name: 'One Dark',
    ansi: {
      background: '#282C34', foreground: '#ABB2BF', cursor: '#528BFF', cursorAccent: '#282C34',
      selectionBackground: '#3E4451AA',
      black: '#3F4451', red: '#E06C75', green: '#98C379', yellow: '#E5C07B',
      blue: '#61AFEF', magenta: '#C678DD', cyan: '#56B6C2', white: '#ABB2BF',
      brightBlack: '#4F5666', brightRed: '#FF7B86', brightGreen: '#B5E890', brightYellow: '#FFD68A',
      brightBlue: '#7DC1FF', brightMagenta: '#DE9BFF', brightCyan: '#66D9E3', brightWhite: '#FFFFFF'
    },
    ui: {bg: '#282C34', panel: '#21252B', border: '#3E4451', text: '#ABB2BF', dim: '#7F848E', accent: '#61AFEF'}
  },
  {
    id: 'dracula',
    name: 'Dracula',
    ansi: {
      background: '#282A36', foreground: '#F8F8F2', cursor: '#F8F8F2', cursorAccent: '#282A36',
      selectionBackground: '#44475A99',
      black: '#21222C', red: '#FF5555', green: '#50FA7B', yellow: '#F1FA8C',
      blue: '#BD93F9', magenta: '#FF79C6', cyan: '#8BE9FD', white: '#F8F8F2',
      brightBlack: '#6272A4', brightRed: '#FF6E6E', brightGreen: '#69FF94', brightYellow: '#FFFFA5',
      brightBlue: '#D6ACFF', brightMagenta: '#FF92DF', brightCyan: '#A4FFFF', brightWhite: '#FFFFFF'
    },
    ui: {bg: '#282A36', panel: '#21222C', border: '#44475A', text: '#F8F8F2', dim: '#9AA0B5', accent: '#BD93F9'}
  },
  {
    id: 'solarized-dark',
    name: 'Solarized Dark',
    ansi: {
      background: '#002B36', foreground: '#839496', cursor: '#93A1A1', cursorAccent: '#002B36',
      selectionBackground: '#0F4A5799',
      black: '#073642', red: '#DC322F', green: '#859900', yellow: '#B58900',
      blue: '#268BD2', magenta: '#D33682', cyan: '#2AA198', white: '#EEE8D5',
      brightBlack: '#002B36', brightRed: '#CB4B16', brightGreen: '#586E75', brightYellow: '#657B83',
      brightBlue: '#839496', brightMagenta: '#6C71C4', brightCyan: '#93A1A1', brightWhite: '#FDF6E3'
    },
    ui: {bg: '#002B36', panel: '#073642', border: '#0F4A57', text: '#93A1A1', dim: '#657B83', accent: '#2AA198'}
  },
  {
    id: 'gruvbox-dark',
    name: 'Gruvbox Dark',
    ansi: {
      background: '#282828', foreground: '#EBDBB2', cursor: '#EBDBB2', cursorAccent: '#282828',
      selectionBackground: '#50494599',
      black: '#282828', red: '#CC241D', green: '#98971A', yellow: '#D79921',
      blue: '#458588', magenta: '#B16286', cyan: '#689D6A', white: '#A89984',
      brightBlack: '#928374', brightRed: '#FB4934', brightGreen: '#B8BB26', brightYellow: '#FABD2F',
      brightBlue: '#83A598', brightMagenta: '#D3869B', brightCyan: '#8EC07C', brightWhite: '#EBDBB2'
    },
    ui: {bg: '#282828', panel: '#1D2021', border: '#3C3836', text: '#EBDBB2', dim: '#928374', accent: '#D79921'}
  },
  {
    id: 'nord',
    name: 'Nord',
    ansi: {
      background: '#2E3440', foreground: '#D8DEE9', cursor: '#88C0D0', cursorAccent: '#2E3440',
      selectionBackground: '#434C5EAA',
      black: '#3B4252', red: '#BF616A', green: '#A3BE8C', yellow: '#EBCB8B',
      blue: '#81A1C1', magenta: '#B48EAD', cyan: '#88C0D0', white: '#E5E9F0',
      brightBlack: '#4C566A', brightRed: '#BF616A', brightGreen: '#A3BE8C', brightYellow: '#EBCB8B',
      brightBlue: '#81A1C1', brightMagenta: '#B48EAD', brightCyan: '#8FBCBB', brightWhite: '#ECEFF4'
    },
    ui: {bg: '#2E3440', panel: '#272C36', border: '#434C5E', text: '#D8DEE9', dim: '#7B88A1', accent: '#88C0D0'}
  }
]

/** 未配置/非法 id 时回落默认主题。 */
export function resolveTerminalTheme(id?: string | null): TerminalThemePreset {
  return TERMINAL_THEMES.find((t) => t.id === id) || TERMINAL_THEMES[0]
}

/** #RRGGBB → "r g b"(Tailwind rgb(var(--x-rgb) / alpha) 需要三元组)。 */
export function hexToRgbTriplet(hex: string): string {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex.trim())
  if (!m) return '0 0 0'
  const v = parseInt(m[1], 16)
  return `${(v >> 16) & 255} ${(v >> 8) & 255} ${v & 255}`
}

/** 终端根节点内联 CSS 变量: 六色 + 对应 rgb 三元组, 覆盖 :root 默认值。 */
export function terminalThemeCssVars(t: TerminalThemePreset): Record<string, string> {
  const keys = ['bg', 'panel', 'border', 'text', 'dim', 'accent'] as const
  const out: Record<string, string> = {}
  for (const k of keys) {
    out[`--tl-term-${k}`] = t.ui[k]
    out[`--tl-term-${k}-rgb`] = hexToRgbTriplet(t.ui[k])
  }
  return out
}

/** 查找高亮装饰色随主题 accent 派生, 避免换肤后查找条与终端不协调。 */
export function findDecorations(t: TerminalThemePreset) {
  const accent = t.ui.accent
  return {
    matchBackground: accent + '22',
    matchBorder: accent + '66',
    matchOverviewRuler: accent,
    activeMatchBackground: accent + '44',
    activeMatchBorder: accent,
    activeMatchColorOverviewRuler: accent
  }
}
