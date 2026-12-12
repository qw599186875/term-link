/**
 * 全局原生右键菜单屏蔽。
 *
 * 背景: WebView2 在未自定义右键的空白区域会弹出浏览器原生菜单, 其中的“刷新”会整页重载,
 * 导致所有 SSH 会话/终端状态丢失。这里在捕获阶段统一拦截:
 *   - .xterm 终端区域: 直接拦截(xterm 自带选择/复制能力, 不需要浏览器菜单);
 *   - 输入框/文本域/可编辑区: 放行, 保留系统输入法、拼写检查等原生菜单;
 *   - 显式标注 data-native-contextmenu 的元素: 放行(个别页面需要原生菜单时使用);
 *   - 其余区域: preventDefault 屏蔽。
 *
 * 注意: 只调用 preventDefault, 不调用 stopPropagation,
 * 因此组件自身通过 @contextmenu 定义的自定义菜单仍能正常弹出。
 */
const NATIVE_MENU_SELECTOR = 'input, textarea, [contenteditable="true"], [data-native-contextmenu]'

/** 安装全局右键拦截; 重复调用安全(幂等)。 */
export function installNativeMenuGuard(): void {
  document.addEventListener(
    'contextmenu',
    (ev: MouseEvent) => {
      const target = ev.target
      if (!(target instanceof Element)) return
      // 终端区域优先拦截, 避免 .xterm 内部隐藏 textarea 命中下面的放行规则
      if (target.closest('.xterm')) {
        ev.preventDefault()
        return
      }
      // 可编辑区域保留原生菜单
      if (target.closest(NATIVE_MENU_SELECTOR)) return
      ev.preventDefault()
    },
    true
  )
}
