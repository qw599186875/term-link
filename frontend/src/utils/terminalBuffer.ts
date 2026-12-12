// xterm 缓冲区序列化: 保存输出、复制全部输出共用, 避免两处重复遍历。
import type {IBuffer} from '@xterm/xterm'

/** 把缓冲区(含回滚区)逐行转为纯文本, 行尾空白由 translateToString(true) 去掉。 */
export function bufferToText(buf: IBuffer | null | undefined): string {
  if (!buf) return ''
  const lines: string[] = []
  for (let i = 0; i < buf.length; i++) {
    lines.push(buf.getLine(i)?.translateToString(true) || '')
  }
  return lines.join('\n')
}
