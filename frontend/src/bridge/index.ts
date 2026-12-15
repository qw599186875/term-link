// 统一桥接层: 对后端绑定方法进行再导出, 并暴露事件订阅与运行时 API。
// 组件/Store 一律经由本模块调用后端, 不直接触碰生成的 bindings。
export * from '../../bindings/termlink/backend/app/app'
export * from './runtime'
export * from './events'
