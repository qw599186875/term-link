import type {GlobalThemeOverrides} from 'naive-ui'
import {buildNaiveOverrides, buildPalette} from './skins'

/**
 * 主题入口(兼容层): 皮肤全部由 theme/skins.ts 管理。
 * - palette: 默认「蓝紫·深」调色板, 供旧引用兜底
 * - themeOverrides(dark[, palette]): 生成 Naive UI 覆盖
 */
export * from './skins'

/** @deprecated 直接使用 SkinPalette */
export type {SkinPalette as ThemePalette} from './skins'

/** 默认「蓝紫·深」调色板。 */
export const palette = buildPalette('blue', 'dark')

/** 依据主题生成 Naive UI 主题覆盖(默认蓝紫, 可传入自定义调色板)。 */
export function themeOverrides(dark: boolean, colors?: ReturnType<typeof buildPalette>): GlobalThemeOverrides {
  const mode = dark ? 'dark' : 'light'
  const p = colors ?? buildPalette('blue', mode)
  return buildNaiveOverrides(mode, p)
}
