/**
 * 多窗口批量执行网格布局纯函数。
 * 返回每个窗口在容器中的百分比矩形, 供 TabArea 绝对定位使用。
 */
export type ColumnPref = 'auto' | 1 | 2 | 3 | 4

export interface GridCell {
  left: number
  top: number
  width: number
  height: number
}

export interface GridLayout {
  cols: number
  rows: number
  cells: GridCell[]
}

/** 计算 N 个窗口的均分网格布局。auto 取近似方阵列数, 手动列数不超过窗口数。 */
export function computeGrid(count: number, columnPref: ColumnPref = 'auto'): GridLayout {
  const n = Math.max(0, Math.floor(count))
  if (!n) return {cols: 0, rows: 0, cells: []}
  const cols = columnPref === 'auto' ? Math.ceil(Math.sqrt(n)) : Math.max(1, Math.min(columnPref, n))
  const rows = Math.ceil(n / cols)
  const w = 100 / cols
  const h = 100 / rows
  const cells: GridCell[] = []
  for (let i = 0; i < n; i++) {
    const col = i % cols
    const row = Math.floor(i / cols)
    cells.push({
      left: col * w,
      top: row * h,
      width: w,
      height: h
    })
  }
  return {cols, rows, cells}
}

/** 百分比矩形 -> 内联样式。 */
export function cellStyle(cell: GridCell | undefined | null): Record<string, string> {
  if (!cell) return {left: '0%', top: '0%', width: '100%', height: '100%'}
  return {
    left: `${cell.left}%`,
    top: `${cell.top}%`,
    width: `${cell.width}%`,
    height: `${cell.height}%`
  }
}
