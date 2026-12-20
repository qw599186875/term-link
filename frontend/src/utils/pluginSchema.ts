/**
 * 插件声明式面板(schema DSL)类型与纯函数辅助。
 * 后端插件清单的 contributes.panels[].ui.schema 描述三栏/tab/字段/列表/动作,
 * 由 SchemaPanel.vue 通用渲染, 不为单个插件写死界面逻辑。
 */

/** 动作禁用条件: 全部给出条件命中时禁用。 */
export interface DisabledWhen {
  /** 取 state 中的字段 */
  key: string
  /** 值为空(空串/null/undefined/空数组)时禁用 */
  empty?: boolean
  /** 值等于给定值时禁用 */
  equals?: string | number | boolean
  /** 值不等于给定值时禁用 */
  notEquals?: string | number | boolean
  /** 值为真/假时禁用 */
  truthy?: boolean
}

/** 动作点击前弹出的输入框(如配置名称/分享码)。 */
export interface ActionPrompt {
  title?: string
  message?: string
  placeholder?: string
  defaultValue?: string
  /** 默认值取列表当前选中项的标题字段(编辑/保存配置预填旧名) */
  defaultFromSelected?: boolean
}

/** 面板动作(按钮): 点击后调用插件后端方法。 */
export interface SchemaAction {
  label: string
  method: string
  variant?: 'primary' | 'default' | 'danger'
  /** 同一行按钮归为一组(按声明顺序排列, 组间换行) */
  row?: string
  /** 二次确认文案 */
  confirm?: string
  /** 点击前弹出输入框 */
  prompt?: ActionPrompt
  /** 点击前弹出文件选择框, 选中文件内容以 params.file 传入 */
  openFile?: boolean
  fileTitle?: string
  /** 允许的扩展名(不含点), 默认 json/txt */
  fileExtensions?: string[]
  /** 点击后需要先在列表中选中项(配置列表项) */
  disabledWhen?: DisabledWhen
}

/** 字段类型: 文本/多行文本/下拉/单选/提示文字。 */
export type SchemaFieldType = 'text' | 'textarea' | 'select' | 'radio' | 'hint'

/** 选项(下拉/单选)。 */
export interface SchemaOption {
  label: string
  value: string
}

/** 面板字段。 */
export interface SchemaField {
  key?: string
  label?: string
  type: SchemaFieldType
  placeholder?: string
  /** 等宽字体(密钥/十六进制/密文) */
  mono?: boolean
  readonly?: boolean
  /** 多行文本随列高伸展(输入/输出框) */
  grow?: boolean
  rows?: number
  /** 支持拖入文本文件(读取内容填入输入框) */
  dropFile?: boolean
  /** 敏感值提供显示/隐藏切换(密钥/私钥) */
  secret?: boolean
  /** 提示文字(type=hint) */
  text?: string
  options?: SchemaOption[]
}

/** 一列中的页签(如 SM2/SM3/SM4), 选中值写回 state[stateKey]。 */
export interface SchemaTabItem {
  id: string
  label: string
  fields?: SchemaField[]
  actions?: SchemaAction[]
}

/** 页签配置。 */
export interface SchemaTabs {
  stateKey: string
  items: SchemaTabItem[]
}

/** 列表项加载动作(列表中每项的快捷按钮, 如「加载」)。 */
export interface SchemaListItemAction {
  label: string
  method: string
}

/** 数据列表(如已保存配置列表): 点击选中写入 state[selectKey]。 */
export interface SchemaList {
  stateKey: string
  selectKey: string
  titleField?: string
  subtitleField?: string
  /** 显示为标签的字段(算法标签) */
  tagField?: string
  emptyText?: string
  /** 面板打开时自动调用的初始化方法(如 configs.list) */
  loadMethod?: string
  /** 列表项上的快捷动作(先选中该项再调用) */
  itemAction?: SchemaListItemAction
}

/** 一列布局。 */
export interface SchemaColumn {
  title?: string
  /** 网格列宽(如 1.05fr / 2.1fr / 1fr) */
  width?: string
  tabs?: SchemaTabs
  fields?: SchemaField[]
  lists?: SchemaList[]
  actions?: SchemaAction[]
}

/** 面板布局(目前仅 columns)。 */
export interface SchemaLayout {
  type?: string
  columns: SchemaColumn[]
}

/** 插件面板声明式界面。 */
export interface PluginSchema {
  version?: number
  state?: Record<string, any>
  layout?: SchemaLayout
}

/** 把后端返回的 any 安全收窄为 PluginSchema(缺少 layout 时返回空列)。 */
export function normalizeSchema(raw: any): PluginSchema {
  if (!raw || typeof raw !== 'object') return {state: {}, layout: {type: 'columns', columns: []}}
  const s = raw as PluginSchema
  if (!s.layout || !Array.isArray(s.layout.columns)) {
    return {...s, state: s.state || {}, layout: {type: 'columns', columns: []}}
  }
  return {...s, state: s.state || {}}
}

/** 判断值是空(空串/null/undefined/空数组/空对象)。 */
export function isEmptyValue(v: any): boolean {
  if (v === null || v === undefined) return true
  if (typeof v === 'string') return v.trim() === ''
  if (Array.isArray(v)) return v.length === 0
  if (typeof v === 'object') return Object.keys(v).length === 0
  return false
}

/** 计算动作是否应禁用。 */
export function actionDisabled(action: SchemaAction, state: Record<string, any>): boolean {
  const c = action.disabledWhen
  if (!c) return false
  const v = state[c.key]
  if (c.empty === true && isEmptyValue(v)) return true
  if (c.empty === false && !isEmptyValue(v)) return true
  if (c.equals !== undefined && String(v ?? '') === String(c.equals)) return true
  if (c.notEquals !== undefined && String(v ?? '') !== String(c.notEquals)) return true
  if (c.truthy === true && !v) return true
  if (c.truthy === false && v) return true
  return false
}

/** 取列表当前选中项的标题(供 prompt.defaultFromSelected 预填)。 */
export function selectedListTitle(schema: PluginSchema, state: Record<string, any>): string {
  const layout = schema.layout
  if (!layout) return ''
  for (const col of layout.columns) {
    for (const list of col.lists || []) {
      const sel = state[list.selectKey]
      if (!sel) continue
      const rows = state[list.stateKey]
      if (!Array.isArray(rows)) continue
      const hit = rows.find((r: any) => String(r?.id ?? '') === String(sel))
      if (!hit) continue
      const tf = list.titleField || 'name'
      return String(hit[tf] ?? '')
    }
  }
  return ''
}

/** 解析动作 prompt 的默认值。 */
export function promptDefault(action: SchemaAction, schema: PluginSchema, state: Record<string, any>): string {
  const p = action.prompt
  if (!p) return ''
  if (p.defaultValue) return p.defaultValue
  if (p.defaultFromSelected) {
    const t = selectedListTitle(schema, state)
    if (t) return t
  }
  return ''
}

/** 把动作按 row 分组(未指定 row 的动作各自成组, 保持声明顺序)。 */
export function groupActions(actions: SchemaAction[] | undefined): {row: string; items: SchemaAction[]}[] {
  const out: {row: string; items: SchemaAction[]}[] = []
  for (const a of actions || []) {
    if (a.row) {
      const g = out.find((x) => x.row === a.row)
      if (g) g.items.push(a)
      else out.push({row: a.row, items: [a]})
    } else {
      out.push({row: `__single_${out.length}`, items: [a]})
    }
  }
  return out
}

/** 合并插件返回的 state 补丁到面板状态(保持响应式对象引用)。 */
export function applyStatePatch(state: Record<string, any>, patch: Record<string, any> | null | undefined) {
  if (!patch || typeof patch !== 'object') return
  for (const k of Object.keys(patch)) {
    state[k] = patch[k]
  }
}

/** 插件运行状态中文名。 */
export function pluginStatusText(status: string): string {
  switch (status) {
    case 'running': return '运行中'
    case 'stopped': return '已停止'
    case 'pending': return '待授权'
    case 'error': return '异常'
    default: return status || '未知'
  }
}

/** 插件运行状态圆点颜色(跟随主题变量)。 */
export function pluginStatusDotClass(status: string): string {
  switch (status) {
    case 'running': return 'bg-success'
    case 'pending': return 'bg-warn'
    case 'error': return 'bg-danger'
    default: return 'bg-text-dim/60'
  }
}

/** 插件运行状态文字颜色。 */
export function pluginStatusTextClass(status: string): string {
  switch (status) {
    case 'running': return 'text-success'
    case 'pending': return 'text-warn'
    case 'error': return 'text-danger'
    default: return 'text-text-sub'
  }
}

/** 插件权限中文名(找不到目录时回退权限 id)。 */
export function pluginPermName(id: string, catalog?: {id: string; name: string}[]): string {
  const hit = catalog?.find((p) => p.id === id)
  if (hit?.name) return hit.name
  switch (id) {
    case 'storage': return '私有存储'
    case 'clipboard': return '剪贴板'
    case 'sessions': return '会话列表（只读）'
    default: return id
  }
}
