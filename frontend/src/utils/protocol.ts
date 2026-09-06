export interface ProtocolMeta {
  key: string
  label: string
  color: string
  defaultPort: number
}

export const PROTOCOLS: ProtocolMeta[] = [
  {key: 'ssh', label: 'SSH', color: '#2DD4BF', defaultPort: 22},
  {key: 'telnet', label: 'Telnet', color: '#60A5FA', defaultPort: 23},
  {key: 'rdp', label: 'RDP', color: '#F87171', defaultPort: 3389},
  {key: 'vnc', label: 'VNC', color: '#FBBF24', defaultPort: 5900},
  {key: 'serial', label: '串口', color: '#7C5CFF', defaultPort: 0},
  {key: 'ftp', label: 'FTP', color: '#34D399', defaultPort: 21}
]

export function protocolMeta(key: string): ProtocolMeta {
  return PROTOCOLS.find((p) => p.key === key) || PROTOCOLS[0]
}
