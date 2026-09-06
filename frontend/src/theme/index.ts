import type {GlobalThemeOverrides} from 'naive-ui'

export interface ThemePalette {
  primary: string
  accent: string
  violet: string
  bg: string
  panel: string
  raised: string
  line: string
  text: string
  textSub: string
  textDim: string
  success: string
  warn: string
  danger: string
  info: string
}

export const palette: ThemePalette = {
  primary: '#3D8BFF',
  accent: '#2DD4BF',
  violet: '#7C5CFF',
  bg: '#0B0F14',
  panel: '#121822',
  raised: '#1A2230',
  line: '#232D3F',
  text: '#E5EAF3',
  textSub: '#8B95A7',
  textDim: '#5B6472',
  success: '#34D399',
  warn: '#FBBF24',
  danger: '#F87171',
  info: '#60A5FA'
}

/** 依据当前主题生成 Naive UI 主题覆盖(以深色为主色调)。 */
export function themeOverrides(dark: boolean): GlobalThemeOverrides {
  const base = {
    common: {
      primaryColor: palette.primary,
      primaryColorHover: '#5C9EFF',
      primaryColorPressed: '#2E74E0',
      primaryColorSuppl: '#2E74E0',
      successColor: palette.success,
      warningColor: palette.warn,
      errorColor: palette.danger,
      infoColor: palette.info,
      borderRadius: '4px',
      fontSize: '13px',
      fontFamily:
        "'PingFang SC', 'Microsoft YaHei', system-ui, -apple-system, sans-serif",
      ...(dark
        ? {
            bodyColor: palette.bg,
            cardColor: palette.raised,
            modalColor: palette.raised,
            popoverColor: palette.raised,
            tableColor: 'transparent',
            tableHeaderColor: palette.panel,
            inputColor: palette.panel,
            inputColorDisabled: '#0D1319',
            actionColor: palette.panel,
            hoverColor: '#1E293B',
            dividerColor: palette.line,
            borderColor: palette.line,
            textColorBase: palette.text,
            textColor1: palette.text,
            textColor2: '#C9D1DF',
            textColor3: palette.textSub
          }
        : {})
    },
    Tree: {
      nodeTextColor: palette.text,
      nodeTextColorHover: palette.text,
      nodeTextColorActive: '#FFFFFF',
      nodeColorHover: '#1A2740',
      nodeColorActive: 'rgba(61,139,255,0.14)',
      arrowColor: palette.textSub
    },
    DataTable: {
      thColor: palette.panel,
      tdColor: 'transparent',
      tdColorHover: '#18202E',
      thTextColor: palette.textSub,
      tdTextColor: palette.text,
      borderColor: palette.line
    },
    Tabs: {
      tabTextColor: palette.textSub,
      tabTextColorActive: palette.text,
      tabTextColorHover: palette.text,
      tabBorderColor: palette.line
    },
    Split: {
      resizableTriggerColor: palette.line
    },
    Tooltip: {
      color: palette.raised
    },
    Dialog: {
      color: palette.raised
    }
  } as GlobalThemeOverrides

  if (dark) {
    return base
  }
  // 亮色主题最小覆盖
  return {
    common: {
      ...(base.common as object),
      primaryColor: palette.primary,
      bodyColor: '#F5F7FA',
      cardColor: '#FFFFFF',
      modalColor: '#FFFFFF',
      tableHeaderColor: '#F0F2F5'
    }
  }
}
