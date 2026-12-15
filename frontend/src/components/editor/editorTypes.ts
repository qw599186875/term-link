import {model} from '../../../wailsjs/go/models'

/**
 * 编辑器数据通道抽象:
 * 独立编辑窗口经本机 RPC 绑定实现(窗口上下文由主进程固定, 前端不传连接/路径)。
 */
export interface EditorIO {
  /** 读取远端文本文件(超过 maxBytes 时后端报错)。 */
  read(maxBytes: number): Promise<model.SftpTextFile>
  /** 保存远端文本文件; 连接/路径由具体适配器填充。 */
  save(req: model.SftpSaveRequest): Promise<model.SftpSaveResult>
  /** 读取全局设置(皮肤/自动保存/大小上限)。 */
  settings(): Promise<model.AppSettings>
}
