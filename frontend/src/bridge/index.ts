// 统一桥接层: 对后端绑定方法进行再导出, 并暴露事件订阅 API。
// 组件/Store 一律经由本模块调用后端, 不直接触碰 wailsjs。
export * from '../../wailsjs/go/app/App'
export * from '../../wailsjs/runtime/runtime'
export * from './events'
