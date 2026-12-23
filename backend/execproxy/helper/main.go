// tlbx-helper: 远端 exec 兼容模式的内置小工具(静态编译后随主程序嵌入)。
//
// 当 sshd 禁止 TCP 转发且目标机没有可用的 Python3 时, 主程序把本工具经 SSH exec
// 上传到远端(通常 ~/.cache/termlink/ 下), 通过 exec 通道的 stdin/stdout 运行。
// 本工具按 mux 协议从 stdin 读取 OPEN/DATA/WINDOW/CLOSE 帧, 代为连接目标 TCP 地址,
// 将数据回写 stdout。所有日志写 stderr, stdout 只承载二进制协议。
package main

import (
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"time"

	"termlink/backend/execproxy/mux"
)

// dialTimeout 远端代连目标 TCP 的超时时间。
const dialTimeout = 10 * time.Second

func main() {
	// 日志仅输出到 stderr, 避免污染 stdout 上的二进制协议流。
	log.SetOutput(os.Stderr)
	log.SetPrefix("tlbx-helper: ")
	log.SetFlags(log.LstdFlags)

	peer := mux.NewPeer(os.Stdin, os.Stdout, func(host string, port uint16) (net.Conn, error) {
		addr := net.JoinHostPort(host, strconv.Itoa(int(port)))
		conn, err := net.DialTimeout("tcp", addr, dialTimeout)
		if err != nil {
			return nil, fmt.Errorf("连接 %s 失败: %w", addr, err)
		}
		return conn, nil
	})
	if err := peer.Handshake(); err != nil {
		log.Printf("握手失败: %v", err)
		os.Exit(2)
	}
	if err := peer.Run(); err != nil && err != io.EOF {
		log.Printf("运行结束: %v", err)
		os.Exit(1)
	}
}
