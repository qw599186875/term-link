// 远程文本编辑的前端预检与显示辅助。
// 真正的二进制/编码校验在后端完成, 这里只拦明显不可编辑的文件, 减少无效请求。

/** 未单独配置时的编辑大小上限(5MB), 与后端默认一致。 */
export const EDITOR_MAX_BYTES_DEFAULT = 5 * 1024 * 1024

/** 明显不是文本的扩展名: 压缩包/可执行/媒体/办公文档/数据库等。 */
const BINARY_EXTS = new Set([
  'exe', 'dll', 'so', 'dylib', 'bin', 'o', 'a', 'lib', 'class', 'pyc', 'pyo', 'obj', 'wasm',
  'zip', 'gz', 'tgz', 'bz2', 'xz', 'zst', '7z', 'rar', 'tar', 'jar', 'war', 'apk', 'deb', 'rpm', 'iso', 'img',
  'png', 'jpg', 'jpeg', 'gif', 'bmp', 'ico', 'webp', 'tif', 'tiff', 'psd', 'svgz',
  'mp3', 'mp4', 'avi', 'mkv', 'mov', 'wmv', 'flv', 'wav', 'flac', 'aac', 'ogg', 'm4a',
  'pdf', 'doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'odt', 'ods', 'odp',
  'db', 'sqlite', 'sqlite3', 'mdb', 'dat', 'pak', 'ttf', 'otf', 'woff', 'woff2', 'eot'
])

/** 取小写扩展名(不含点); 无扩展名返回空串。 */
export function fileExt(name: string): string {
  const base = (name.split(/[\\/]/).pop() || '').trim()
  const i = base.lastIndexOf('.')
  return i > 0 ? base.slice(i + 1).toLowerCase() : ''
}

/** 扩展名是否属于明显的二进制/非文本类型。 */
export function looksBinaryName(name: string): boolean {
  return BINARY_EXTS.has(fileExt(name))
}

export interface EditableCheck {
  ok: boolean
  reason?: string
}

/** 人类可读的字节数(与 SFTP 面板展示风格一致)。 */
export function formatBytes(n: number): string {
  if (!n || n < 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(v >= 100 || i === 0 ? 0 : 1)} ${units[i]}`
}

/** 打开编辑器前的预检: 明显二进制扩展名或超过上限时返回原因。 */
export function checkEditable(name: string, size: number, maxBytes: number): EditableCheck {
  if (looksBinaryName(name)) {
    return {ok: false, reason: `「${name}」不是文本文件, 请下载后用本机工具打开`}
  }
  const limit = Number.isFinite(maxBytes) && maxBytes > 0 ? maxBytes : EDITOR_MAX_BYTES_DEFAULT
  if (Number.isFinite(size) && size > limit) {
    return {ok: false, reason: `文件大小 ${formatBytes(size)} 超过编辑上限 ${formatBytes(limit)}, 请下载后编辑`}
  }
  return {ok: true}
}
