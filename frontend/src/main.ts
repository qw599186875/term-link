import {createApp} from 'vue'
import {createPinia} from 'pinia'
import App from './App.vue'
import DetachedEditorRoot from './components/editor/DetachedEditorRoot.vue'
import PluginWindowRoot from './components/plugin/PluginWindowRoot.vue'
import DetachedMonitorRoot from './components/monitor/DetachedMonitorRoot.vue'
import './styles/index.css'
import './styles/markdown.css'
import {installNativeMenuGuard} from './utils/nativeMenuGuard'

// 先于挂载安装, 覆盖首次渲染后的所有右键事件
installNativeMenuGuard()

/** 独立编辑窗口通过 URL 参数 editor=1 区分(同一入口页面, 后端按窗口名登记上下文)。 */
function isEditorWindow(): boolean {
  return new URLSearchParams(window.location.search).get('editor') === '1'
}

/** 插件面板独立窗口通过 URL 参数 plugin=1 区分(与编辑窗口同进程多窗口)。 */
function isPluginWindow(): boolean {
  return new URLSearchParams(window.location.search).get('plugin') === '1'
}

/** 独立监控窗口通过 URL 参数 monitor=1 区分(同进程多窗口, 窗口名由后端登记上下文)。 */
function isMonitorWindow(): boolean {
  return new URLSearchParams(window.location.search).get('monitor') === '1'
}

function bootstrap() {
  const root = isEditorWindow()
    ? DetachedEditorRoot
    : isPluginWindow()
      ? PluginWindowRoot
      : isMonitorWindow()
        ? DetachedMonitorRoot
        : App
  const app = createApp(root)
  app.use(createPinia())
  app.mount('#app')
}

bootstrap()
