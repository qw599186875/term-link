// 部署公钥「复制命令」文本生成: 与后端 keysx.PublicKeyBody/AuthorizedKeyLine 及 SshDeployKey 的授权行格式保持一致。
// 生成的脚本可直接粘贴到服务器终端执行: 建目录/权限 -> 不存在时追加公钥 -> 末尾校验是否部署成功。

/** POSIX shell 单引号转义(与后端 shellQuote 一致)。 */
function shellQuote(s: string): string {
  return `'${s.replace(/'/g, "'\\''")}'`
}

/**
 * 提取公钥主体(type + base64), 忽略注释与前后空白; 无法解析返回空串。
 * 与后端 keysx.PublicKeyBody 语义一致: 取有效行前两个字段。
 */
export function publicKeyBody(publicKey: string): string {
  const line = (publicKey || '')
    .split(/\r?\n/)
    .map((x) => x.trim())
    .find((x) => x && !x.startsWith('#')) || ''
  if (!line) return ''
  const parts = line.split(/\s+/)
  if (parts.length < 2) return ''
  // 第二段必须是 base64 主体, 避免把任意文本当公钥拼进脚本
  if (!/^[A-Za-z0-9+/=]+$/.test(parts[1])) return ''
  return `${parts[0]} ${parts[1]}`
}

/**
 * 生成可直接粘贴执行的部署脚本(多行 POSIX shell):
 * - 公钥已存在时不重复追加;
 * - 最后一行查询公钥是否已存在于 ~/.ssh/authorized_keys 并输出成功/失败。
 */
export function buildDeployKeyCommand(publicKey: string, comment?: string): string {
  const body = publicKeyBody(publicKey)
  if (!body) return ''
  const c = (comment || '').trim()
  const line = c ? `${body} ${c}` : body
  return [
    'mkdir -p "$HOME/.ssh" && chmod 700 "$HOME/.ssh" && touch "$HOME/.ssh/authorized_keys" && chmod 600 "$HOME/.ssh/authorized_keys"',
    `KEY=${shellQuote(body)}`,
    `LINE=${shellQuote(line)}`,
    'grep -qF -- "$KEY" "$HOME/.ssh/authorized_keys" || printf \'%s\\n\' "$LINE" >> "$HOME/.ssh/authorized_keys"',
    'chmod 600 "$HOME/.ssh/authorized_keys"',
    'if grep -qF -- "$KEY" "$HOME/.ssh/authorized_keys"; then echo "公钥部署成功"; else echo "公钥部署失败"; fi'
  ].join('\n')
}
