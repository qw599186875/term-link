// 树形选择器公共类型: 命令/宏/笔记/会话统一映射为“名称 + 文件夹路径 + 图标/标签”。
import type {Component} from 'vue'

/** 选择树中的一个叶子条目。 */
export interface PickerItem {
  id: string
  name: string
  /** 所属文件夹完整路径(空串表示根)。 */
  folderPath?: string
  sortOrder?: number
  /** 行首图标(会话用协议图标, 命令/宏/笔记用各自图标)。 */
  icon?: Component
  /** 行尾灰色标签, 如 `root@10.0.0.1:22` 或协议名。 */
  tag?: string
  /** 悬浮提示(完整路径/说明)。 */
  hint?: string
  disabled?: boolean
}

/** 一个选择域的数据: 叶子 + 文件夹路径。 */
export interface PickerData {
  items: PickerItem[]
  folders: string[]
}
