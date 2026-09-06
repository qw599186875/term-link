package events

// Emitter 后端 -> 前端事件推送抽象。生产环境由 Wails runtime 实现，
// 单测可注入内存实现验证负载。
type Emitter interface {
	Emit(name string, data any)
}

// Func 便捷适配: 将函数转换为 Emitter。
type Func func(name string, data any)

// Emit 实现 Emitter。
func (f Func) Emit(name string, data any) { f(name, data) }

// NopEmitter 空实现(测试/无窗口环境)。
var NopEmitter Emitter = Func(func(name string, data any) {})
