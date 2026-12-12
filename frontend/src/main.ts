import {createApp} from 'vue'
import {createPinia} from 'pinia'
import App from './App.vue'
import './styles/index.css'
import './styles/markdown.css'
import {installNativeMenuGuard} from './utils/nativeMenuGuard'

// 先于挂载安装, 覆盖首次渲染后的所有右键事件
installNativeMenuGuard()

const app = createApp(App)
app.use(createPinia())
app.mount('#app')
