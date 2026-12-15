import {createApp} from 'vue'
import {createPinia} from 'pinia'
import App from './App.vue'
import DetachedEditorRoot from './components/editor/DetachedEditorRoot.vue'
import './styles/index.css'
import './styles/markdown.css'
import {installNativeMenuGuard} from './utils/nativeMenuGuard'

// 先于挂载安装, 覆盖首次渲染后的所有右键事件
installNativeMenuGuard()

/** 等待 Wails 注入 window.go 后判断当前进程是否为独立编辑窗口(绑定 editorwin.App)。 */
async function detectEditorWindow(): Promise<boolean> {
  for (let i = 0; i < 40; i++) {
    const g = (window as unknown as {go?: {app?: unknown; editorwin?: unknown}}).go
    if (g?.editorwin) return true
    if (g?.app) return false
    await new Promise((r) => setTimeout(r, 50))
  }
  return false
}

async function bootstrap() {
  const editorWindow = await detectEditorWindow()
  const app = createApp(editorWindow ? DetachedEditorRoot : App)
  app.use(createPinia())
  app.mount('#app')
}

void bootstrap()
