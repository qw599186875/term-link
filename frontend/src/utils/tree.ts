// 树形数据结构对账工具: 依据 parentFolderId 关系推导 folderPath 完整路径,
// 用于会话/文件夹/命令/宏/笔记保存前的路径一致性维护。

export interface FolderNode {
  id: string
  name: string
  parentFolderId?: string
  folderPath?: string
  sortOrder?: number
}

export interface LeafNode {
  id: string
  parentFolderId?: string
  folderPath?: string
}

/** 将扁平文件夹列表推导为 {id: 完整路径}。空串表示根。 */
export function deriveFolderPaths<T extends FolderNode>(
  folders: T[]
): Record<string, string> {
  const byId = new Map<string, T>()
  for (const f of folders) byId.set(f.id, f)
  const pathOf = new Map<string, string>()

  const pathOfId = (id: string): string => {
    if (!id) return ''
    const cached = pathOf.get(id)
    if (cached !== undefined) return cached
    const f = byId.get(id)
    if (!f) return ''
    const parent = pathOfId(f.parentFolderId || '')
    const path = parent ? `${parent}/${f.name}` : f.name
    pathOf.set(id, path)
    return path
  }
  for (const f of folders) pathOfId(f.id)
  return Object.fromEntries(pathOf)
}

/** 依据文件夹路径映射, 回填文件夹自身与叶子的 folderPath, 返回新数组。 */
export function reconcileFolderPaths<T extends FolderNode>(folders: T[]): T[] {
  const pathOf = deriveFolderPaths(folders)
  return folders.map((f) => ({...f, folderPath: pathOf[f.id] || ''}) as T)
}

/** 依据父文件夹回填叶子 folderPath(叶子路径 = 父文件夹完整路径)。 */
export function reconcileLeafPaths<T extends LeafNode>(
  leaves: T[],
  folderPathOf: Record<string, string>
): T[] {
  return leaves.map((l) => ({
    ...l,
    folderPath: l.parentFolderId ? folderPathOf[l.parentFolderId] || '' : ''
  }) as T)
}

/** 收集某文件夹下所有子孙文件夹 id(含自身)。 */
export function collectSubtreeIds(
  folders: FolderNode[],
  rootId: string
): Set<string> {
  const childrenOf = new Map<string, string[]>()
  for (const f of folders) {
    const p = f.parentFolderId || ''
    childrenOf.set(p, [...(childrenOf.get(p) || []), f.id])
  }
  const out = new Set<string>()
  const walk = (id: string) => {
    if (out.has(id)) return
    out.add(id)
    for (const c of childrenOf.get(id) || []) walk(c)
  }
  walk(rootId)
  return out
}

/** 由扁平数据生成树级结构(挂到空根下)。 */
export interface BuiltNode<T> {
  item: T
  children: BuiltNode<T>[]
}
export function buildForest<T extends {id: string; parentFolderId?: string; sortOrder?: number}>(
  items: T[]
): BuiltNode<T>[] {
  const childrenOf = new Map<string, T[]>()
  for (const it of items) {
    const p = it.parentFolderId || ''
    childrenOf.set(p, [...(childrenOf.get(p) || []), it])
  }
  const sortFn = (a: T, b: T) => (a.sortOrder ?? 0) - (b.sortOrder ?? 0)
  const walk = (parent: string): BuiltNode<T>[] => {
    const list = childrenOf.get(parent) || []
    list.sort(sortFn)
    return list.map((it) => ({item: it, children: walk(it.id)}))
  }
  return walk('')
}
