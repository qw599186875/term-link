import {FolderOpen, Monitor, Network, ScreenShare, SquareTerminal, Usb} from 'lucide-vue-next'
import type {Component} from 'vue'

export interface ProtocolMeta {
  key: string
  label: string
  color: string
  defaultPort: number
  /** 会话类型图标(图标库 lucide) */
  icon: Component
}

/** 会话类型清单(六种): 类型图标/颜色/默认端口语义集中在此, 会话树/新建会话共用。 */
export const PROTOCOLS: ProtocolMeta[] = [
  {key: 'ssh', label: 'SSH', color: '#2DD4BF', defaultPort: 22, icon: SquareTerminal},
  {key: 'telnet', label: 'Telnet', color: '#60A5FA', defaultPort: 23, icon: Network},
  {key: 'rdp', label: 'RDP', color: '#F87171', defaultPort: 3389, icon: ScreenShare},
  {key: 'vnc', label: 'VNC', color: '#FBBF24', defaultPort: 5900, icon: Monitor},
  {key: 'serial', label: '串口', color: '#7C5CFF', defaultPort: 0, icon: Usb},
  {key: 'ftp', label: 'FTP', color: '#34D399', defaultPort: 21, icon: FolderOpen}
]

export function protocolMeta(key: string): ProtocolMeta {
  return PROTOCOLS.find((p) => p.key === key) || PROTOCOLS[0]
}
