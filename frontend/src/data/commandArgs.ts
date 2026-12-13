/**
 * 常驻运维命令的高频子命令与选项提示。
 *
 * 只收录「第二个词」与「- 开头选项」两类高频内容, 每条一句中文说明;
 * 数据量控制在小规模, 保证候选层一屏内可读, 不追求覆盖各版本全部参数。
 */
export interface ArgTip {
  /** 子命令(如 checkout)或选项(如 --force)。 */
  name: string
  /** 一句话说明。 */
  desc: string
}

export const COMMAND_ARGS: Record<string, ArgTip[]> = {
  git: [
    {name: 'status', desc: '查看工作区状态'},
    {name: 'branch', desc: '列出/新建/删除分支'},
    {name: 'checkout', desc: '切换分支或恢复文件'},
    {name: 'switch', desc: '切换分支(新版推荐)'},
    {name: 'pull', desc: '拉取并合并远端更新'},
    {name: 'push', desc: '推送本地提交到远端'},
    {name: 'fetch', desc: '只拉取远端引用, 不合并'},
    {name: 'commit', desc: '提交暂存区改动'},
    {name: 'log', desc: '查看提交历史'},
    {name: 'diff', desc: '查看工作区/暂存区差异'},
    {name: 'merge', desc: '合并分支'},
    {name: 'rebase', desc: '变基到目标分支'},
    {name: 'stash', desc: '暂存当前未提交改动'},
    {name: 'reset', desc: '回退提交或暂存区'},
    {name: 'remote', desc: '管理远端仓库地址'},
    {name: 'tag', desc: '管理标签'},
    {name: '--force', desc: '强制推送/覆盖'},
    {name: '--amend', desc: '修改最近一次提交'},
    {name: '--hard', desc: 'reset 同时丢弃工作区改动'},
    {name: '--soft', desc: 'reset 保留工作区与暂存区'}
  ],
  docker: [
    {name: 'ps', desc: '列出容器(-a 含已停止)'},
    {name: 'images', desc: '列出本地镜像'},
    {name: 'run', desc: '从镜像创建并启动容器'},
    {name: 'exec', desc: '在运行中的容器内执行命令'},
    {name: 'logs', desc: '查看容器日志(-f 跟随)'},
    {name: 'start', desc: '启动已停止的容器'},
    {name: 'stop', desc: '停止运行中的容器'},
    {name: 'restart', desc: '重启容器'},
    {name: 'rm', desc: '删除容器(-f 强制)'},
    {name: 'rmi', desc: '删除镜像'},
    {name: 'pull', desc: '拉取镜像'},
    {name: 'push', desc: '推送镜像'},
    {name: 'build', desc: '按 Dockerfile 构建镜像'},
    {name: 'compose', desc: 'Compose 多容器编排'},
    {name: 'inspect', desc: '查看容器/镜像详细配置'},
    {name: 'stats', desc: '实时资源占用'},
    {name: '--rm', desc: '容器退出后自动删除'},
    {name: '-it', desc: '交互式终端'},
    {name: '-d', desc: '后台运行'}
  ],
  systemctl: [
    {name: 'start', desc: '启动服务'},
    {name: 'stop', desc: '停止服务'},
    {name: 'restart', desc: '重启服务'},
    {name: 'reload', desc: '重载配置(不中断服务)'},
    {name: 'status', desc: '查看服务状态与最近日志'},
    {name: 'enable', desc: '设置开机自启'},
    {name: 'disable', desc: '取消开机自启'},
    {name: 'list-units', desc: '列出已加载单元'},
    {name: 'daemon-reload', desc: '重载 systemd 单元文件'},
    {name: '--now', desc: '同时执行 enable/start 或 disable/stop'},
    {name: '--no-pager', desc: '输出不分页'}
  ],
  kubectl: [
    {name: 'get', desc: '查看资源(pods/svc/deploy 等)'},
    {name: 'describe', desc: '查看资源详情与事件'},
    {name: 'logs', desc: '查看 Pod 日志(-f 跟随)'},
    {name: 'apply', desc: '按 YAML 创建或更新资源'},
    {name: 'delete', desc: '删除资源'},
    {name: 'exec', desc: '进入 Pod 执行命令'},
    {name: 'edit', desc: '在线编辑资源'},
    {name: 'scale', desc: '调整副本数'},
    {name: 'rollout', desc: '查看/触发滚动更新'},
    {name: 'port-forward', desc: '转发本地端口到 Pod'},
    {name: 'config', desc: '管理 kubeconfig 上下文'},
    {name: '--namespace', desc: '指定命名空间'},
    {name: '-n', desc: '命名空间简写'},
    {name: '-o', desc: '输出格式(json/yaml/wide)'}
  ],
  tar: [
    {name: '-czf', desc: '创建 gzip 压缩包'},
    {name: '-xzf', desc: '解压 gzip 压缩包'},
    {name: '-tzf', desc: '列出压缩包内容'},
    {name: '-rvf', desc: '向已有包追加文件'},
    {name: '-C', desc: '切换到指定目录后再打包/解包'},
    {name: '-v', desc: '显示处理过程'},
    {name: '-f', desc: '指定压缩包文件名'},
    {name: '--exclude', desc: '排除匹配路径'}
  ],
  ssh: [
    {name: '-p', desc: '指定端口'},
    {name: '-i', desc: '指定私钥文件'},
    {name: '-L', desc: '本地端口转发'},
    {name: '-R', desc: '远端端口转发'},
    {name: '-D', desc: '动态 SOCKS 代理'},
    {name: '-N', desc: '只建隧道不执行命令'},
    {name: '-T', desc: '不分配伪终端'},
    {name: '-o', desc: '附加配置项(如 StrictHostKeyChecking=no)'},
    {name: '-v', desc: '输出调试日志'}
  ],
  scp: [
    {name: '-r', desc: '递归复制目录'},
    {name: '-P', desc: '指定端口(大写 P)'},
    {name: '-i', desc: '指定私钥文件'},
    {name: '-C', desc: '传输时压缩'},
    {name: '-p', desc: '保留时间与权限'}
  ],
  rsync: [
    {name: '-avz', desc: '归档+详细+压缩传输'},
    {name: '-e', desc: '指定远端 shell/端口'},
    {name: '-r', desc: '递归目录'},
    {name: '-a', desc: '归档模式(保留权限/时间/链接)'},
    {name: '--delete', desc: '删除目标端多余文件'},
    {name: '--exclude', desc: '排除匹配路径'},
    {name: '-P', desc: '显示进度并支持断点续传'}
  ],
  journalctl: [
    {name: '-u', desc: '只看指定服务'},
    {name: '-f', desc: '实时跟随输出'},
    {name: '-n', desc: '只看最后 N 行'},
    {name: '--since', desc: '起始时间(如 "1 hour ago")'},
    {name: '--until', desc: '截止时间'},
    {name: '-p', desc: '按优先级过滤'},
    {name: '-b', desc: '只看本次启动'},
    {name: '-x', desc: '附加解释信息'}
  ],
  curl: [
    {name: '-X', desc: '指定 HTTP 方法'},
    {name: '-H', desc: '添加请求头'},
    {name: '-d', desc: '发送请求体'},
    {name: '-o', desc: '保存到指定文件'},
    {name: '-O', desc: '按远端文件名保存'},
    {name: '-L', desc: '跟随重定向'},
    {name: '-I', desc: '只取响应头'},
    {name: '-u', desc: 'Basic 认证 用户:密码'},
    {name: '-k', desc: '跳过证书校验'},
    {name: '--data', desc: '发送表单/JSON 数据'}
  ],
  find: [
    {name: '-name', desc: '按文件名匹配(区分大小写)'},
    {name: '-iname', desc: '按文件名匹配(忽略大小写)'},
    {name: '-type', desc: '按类型过滤(f 文件 / d 目录)'},
    {name: '-size', desc: '按大小过滤(如 +100M)'},
    {name: '-mtime', desc: '按修改天数过滤'},
    {name: '-perm', desc: '按权限位过滤'},
    {name: '-maxdepth', desc: '限制递归深度'},
    {name: '-exec', desc: '对命中项执行命令'},
    {name: '-delete', desc: '删除命中项'}
  ]
}

/** 该命令是否有参数提示数据。 */
export function hasArgTips(command: string): boolean {
  return Boolean(command && COMMAND_ARGS[command])
}
