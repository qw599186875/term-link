//go:build windows

package localterm

import (
	"errors"

	"github.com/UserExistsError/conpty"
)

// winPty 基于 ConPTY。
type winPty struct {
	pty *conpty.ConPty
}

func (w *winPty) Read(p []byte) (int, error)  { return w.pty.Read(p) }
func (w *winPty) Write(p []byte) (int, error) { return w.pty.Write(p) }
func (w *winPty) Resize(width, height int) error {
	return w.pty.Resize(width, height)
}
func (w *winPty) Close()   { _ = w.pty.Close() }
func (w *winPty) Pid() int { return w.pty.Pid() }

func platformSpawn(commandLine string, opt SpawnOption) (platformPty, error) {
	if !conpty.IsConPtyAvailable() {
		return nil, errors.New("localterm: 当前系统不支持 ConPTY")
	}
	var opts []conpty.ConPtyOption
	opts = append(opts, conpty.ConPtyDimensions(opt.Cols, opt.Rows))
	if opt.Cwd != "" {
		opts = append(opts, conpty.ConPtyWorkDir(opt.Cwd))
	}
	pty, err := conpty.Start(commandLine, opts...)
	if err != nil {
		return nil, err
	}
	return &winPty{pty: pty}, nil
}
