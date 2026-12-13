// 远程编辑器: 文件扩展名 → CodeMirror 语言映射与懒加载。
// languageIdForFile/LANG_LABELS 为纯函数与常量, 供临时校验脚本直接复用。
import type {Extension} from '@codemirror/state'

export type LangId =
  | 'text'
  | 'javascript'
  | 'typescript'
  | 'json'
  | 'python'
  | 'html'
  | 'css'
  | 'markdown'
  | 'yaml'
  | 'sql'
  | 'shell'
  | 'ini'
  | 'nginx'

const EXT_TO_LANG: Record<string, LangId> = {
  js: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  jsx: 'javascript',
  ts: 'typescript',
  mts: 'typescript',
  cts: 'typescript',
  tsx: 'typescript',
  json: 'json',
  jsonc: 'json',
  json5: 'json',
  py: 'python',
  pyw: 'python',
  html: 'html',
  htm: 'html',
  xhtml: 'html',
  css: 'css',
  scss: 'css',
  less: 'css',
  md: 'markdown',
  markdown: 'markdown',
  mdx: 'markdown',
  yml: 'yaml',
  yaml: 'yaml',
  sql: 'sql',
  sh: 'shell',
  bash: 'shell',
  zsh: 'shell',
  ksh: 'shell',
  fish: 'shell',
  profile: 'shell',
  bashrc: 'shell',
  zshrc: 'shell',
  ini: 'ini',
  conf: 'ini',
  cfg: 'ini',
  properties: 'ini',
  env: 'ini',
  nginx: 'nginx'
}

/** 语言展示名(状态栏用)。 */
export const LANG_LABELS: Record<LangId, string> = {
  text: '纯文本',
  javascript: 'JavaScript',
  typescript: 'TypeScript',
  json: 'JSON',
  python: 'Python',
  html: 'HTML',
  css: 'CSS',
  markdown: 'Markdown',
  yaml: 'YAML',
  sql: 'SQL',
  shell: 'Shell',
  ini: 'INI/配置',
  nginx: 'Nginx'
}

/** 按文件名推断语言 id; 未知扩展名回落纯文本。 */
export function languageIdForFile(name: string): LangId {
  const base = (name.split(/[\\/]/).pop() || '').trim()
  const i = base.lastIndexOf('.')
  if (i <= 0) return 'text'
  return EXT_TO_LANG[base.slice(i + 1).toLowerCase()] || 'text'
}

/** 懒加载语言扩展; 纯文本返回空扩展(仅保留基础编辑能力)。 */
export async function loadLanguage(id: LangId): Promise<Extension> {
  switch (id) {
    case 'javascript':
      return (await import('@codemirror/lang-javascript')).javascript()
    case 'typescript':
      return (await import('@codemirror/lang-javascript')).javascript({typescript: true, jsx: true})
    case 'json':
      return (await import('@codemirror/lang-json')).json()
    case 'python':
      return (await import('@codemirror/lang-python')).python()
    case 'html':
      return (await import('@codemirror/lang-html')).html()
    case 'css':
      return (await import('@codemirror/lang-css')).css()
    case 'markdown':
      return (await import('@codemirror/lang-markdown')).markdown()
    case 'yaml':
      return (await import('@codemirror/lang-yaml')).yaml()
    case 'sql':
      return (await import('@codemirror/lang-sql')).sql()
    case 'shell': {
      const [{StreamLanguage}, {shell}] = await Promise.all([
        import('@codemirror/language'),
        import('@codemirror/legacy-modes/mode/shell')
      ])
      return StreamLanguage.define(shell)
    }
    case 'ini': {
      const [{StreamLanguage}, {properties}] = await Promise.all([
        import('@codemirror/language'),
        import('@codemirror/legacy-modes/mode/properties')
      ])
      return StreamLanguage.define(properties)
    }
    case 'nginx': {
      const [{StreamLanguage}, {nginx}] = await Promise.all([
        import('@codemirror/language'),
        import('@codemirror/legacy-modes/mode/nginx')
      ])
      return StreamLanguage.define(nginx)
    }
    default:
      return []
  }
}
