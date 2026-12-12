// 文件夹路径工具(纯函数): 树形选择器与目标文件夹选择共用。
// 约定: '' 表示根, 其他统一为 '/a/b' 形式, 保证排序时父级总在子级之前。

/** 归一化路径: 去重斜杠、去首尾斜杠, 空结果表示根。 */
export function normalizeFolderPath(p?: string): string {
  const s = (p || '').trim().replace(/\/+/g, '/').replace(/^\/+|\/+$/g, '')
  return s ? '/' + s : ''
}

/** 父文件夹路径; 根返回 ''。 */
export function parentFolderOf(path: string): string {
  if (!path) return ''
  const i = path.lastIndexOf('/')
  return i <= 0 ? '' : path.slice(0, i)
}

/** 拼接子文件夹完整路径。 */
export function joinFolderPath(parent: string, name: string): string {
  const n = '/' + (name || '').trim().replace(/^\/+|\/+$/g, '')
  return parent ? parent + n : n
}

/** 收集路径及其全部祖先链, 去重后按字典序排序(父级在前)。 */
export function collectFolderPaths(raw: string[]): string[] {
  const seen = new Set<string>()
  for (const item of raw) {
    let p = normalizeFolderPath(item)
    const chain: string[] = []
    while (p) {
      chain.push(p)
      p = parentFolderOf(p)
    }
    for (let i = chain.length - 1; i >= 0; i--) seen.add(chain[i])
  }
  return Array.from(seen).sort((a, b) => a.localeCompare(b))
}

export interface FolderRow {
  path: string
  name: string
  depth: number
}

/** 把文件夹路径列表展开为带层级的行(父级在子级之前)。 */
export function buildFolderRows(paths: string[]): FolderRow[] {
  return collectFolderPaths(paths).map((path) => {
    const name = path.split('/').filter(Boolean).pop() || '/'
    const depth = path.split('/').filter(Boolean).length - 1
    return {path, name, depth}
  })
}
