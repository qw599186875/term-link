// 宏按键字符转义: 存储/编辑用字面 "\\r"(反斜杠+r), 回放时还原成真正的回车控制字符。
// 兼容旧数据里直接保存的控制字符(\r/\n)。

/** 把控制字符转成可显示的字面转义(录制与保存时调用)。 */
export function escapeMacroKey(text: string): string {
  return text.replace(/\r/g, '\\r').replace(/\n/g, '\\n')
}

/** 把字面转义还原成控制字符(回放发送前调用); 已是控制字符的旧数据原样保留。 */
export function unescapeMacroKey(text: string): string {
  return text.replace(/\\r/g, '\r').replace(/\\n/g, '\n')
}
