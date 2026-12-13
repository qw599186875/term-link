/**
 * 系统文件拖放桥(仅上传方向)。
 *
 * Wails v2 需要窗口选项 EnableFileDrop 才会把拖入文件的真实本地路径交给前端;
 * OnFileDrop 是全局单例(重复注册会被忽略), 因此由 App.vue 统一注册一次, 再按落点
 * 坐标定位具体面板并派发 tl-files-dropped 事件, 避免每个 SFTP 面板各自注册。
 *
 * 落点元素必须在 CSS 里声明 `--wails-drop-target: drop`(自定义属性会继承给子元素),
 * 这样 useDropTarget=true 时 Wails 只在落在该元素内才回调, 并自动加
 * `wails-drop-target-active` 类供界面做拖拽高亮。
 */
import {onBeforeUnmount, onMounted} from 'vue'
import {OnFileDrop, OnFileDropOff} from '@/bridge'

export const FILES_DROPPED_EVENT = 'tl-files-dropped'

export interface FilesDroppedDetail {
  /** 拖入的文件/文件夹绝对路径(文件夹递归由后端处理)。 */
  paths: string[]
  /** 命中的落点元素(带 data-drop-zone 标记), 未命中为 null。 */
  target: HTMLElement | null
}

/** 在 App 根组件调用一次即可。 */
export function useNativeFileDrop() {
  onMounted(() => {
    OnFileDrop((x: number, y: number, paths: string[]) => {
      if (!paths?.length) return
      const el = document.elementFromPoint(x, y) as HTMLElement | null
      const target = el?.closest<HTMLElement>('[data-drop-zone]') || null
      window.dispatchEvent(new CustomEvent<FilesDroppedDetail>(FILES_DROPPED_EVENT, {
        detail: {paths, target}
      }))
    }, true)
  })
  onBeforeUnmount(() => OnFileDropOff())
}
