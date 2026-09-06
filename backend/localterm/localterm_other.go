//go:build !windows

package localterm

import "errors"

type unixPty struct{}

func (u *unixPty) Read(p []byte) (int, error) { return 0, errors.New("localterm: 未实现") }
func (u *unixPty) Write(p []byte) (int, error) {
	return 0, errors.New("localterm: 未实现")
}
func (u *unixPty) Resize(width, height int) error {
	return errors.New("localterm: 未实现")
}
func (u *unixPty) Close()   {}
func (u *unixPty) Pid() int { return 0 }

func platformSpawn(commandLine string, opt SpawnOption) (platformPty, error) {
	return nil, errors.New("localterm: 非 Windows 平台暂用 creack/pty 方案, 待实现")
}
