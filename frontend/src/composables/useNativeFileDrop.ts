/**
 * 系统文件拖放桥(仅上传方向)。
 *
 * Wails v3 由运行时在页面监听系统文件拖入: 落点元素需要声明 `data-file-drop-target`
 * (悬停时运行时自动加 `file-drop-target-active` 类), 松手后后端触发
 * WindowFilesDropped 事件; main.go 把路径与落点坐标转发为自定义事件 tl-files-dropped。
 * 这里由 App.vue 统一订阅一次, 再按落点坐标定位具体面板并派发同名 DOM 事件,
 * 避免每个 SFTP 面板各自订阅后端事件。
 */
import {onBeforeUnmount, onMounted} from 'vue'
import {on, EVT} from '@/bridge'
import {isNativeDragOutActive} from '@/utils/nativeDragOut'

export const FILES_DROPPED_EVENT = 'tl-files-dropped'

export interface FilesDroppedDetail {
  /** 拖入的文件/文件夹绝对路径(文件夹递归由后端处理)。 */
  paths: string[]
  /** 命中的落点元素(带 data-drop-zone 标记), 未命中为 null。 */
  target: HTMLElement | null
}

/** 后端转发的拖放负载(与 main.go 发出的结构一致)。 */
interface BackendFilesDroppedPayload {
  paths?: string[]
  x?: number
  y?: number
  elementId?: string
}

/** 在 App 根组件调用一次即可。 */
export function useNativeFileDrop() {
  let off: (() => void) | null = null
  onMounted(() => {
    off = on<BackendFilesDroppedPayload>(EVT.filesDropped, (p) => {
      // 应用内拖出下载触发的拖拽事件不是外部上传, 期间(含宽限期)忽略
      if (isNativeDragOutActive()) return
      const paths = p?.paths
      if (!paths?.length) return
      let target: HTMLElement | null = null
      if (typeof p.x === 'number' && typeof p.y === 'number') {
        const el = document.elementFromPoint(p.x, p.y) as HTMLElement | null
        target = el?.closest<HTMLElement>('[data-drop-zone]') || null
      }
      if (!target && p.elementId) {
        const byId = document.getElementById(p.elementId)
        target = byId?.closest<HTMLElement>('[data-drop-zone]') || null
      }
      window.dispatchEvent(new CustomEvent<FilesDroppedDetail>(FILES_DROPPED_EVENT, {
        detail: {paths, target}
      }))
    })
  })
  onBeforeUnmount(() => {
    off?.()
    off = null
  })
}
