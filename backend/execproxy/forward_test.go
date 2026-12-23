package execproxy

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/crypto/ssh"
)

// TestIsForwardProhibited 验证仅将 Reason=Prohibited 的 OpenChannelError 判定为禁止转发。
func TestIsForwardProhibited(t *testing.T) {
	if !IsForwardProhibited(&ssh.OpenChannelError{Reason: ssh.Prohibited, Message: "administratively prohibited"}) {
		t.Fatalf("Prohibited 应判定为禁止转发")
	}
	if !IsForwardProhibited(fmt.Errorf("包装: %w", &ssh.OpenChannelError{Reason: ssh.Prohibited})) {
		t.Fatalf("包装后的 Prohibited 应判定为禁止转发")
	}
	if IsForwardProhibited(&ssh.OpenChannelError{Reason: ssh.ConnectionFailed, Message: "connect failed"}) {
		t.Fatalf("ConnectionFailed 不应判定为禁止转发")
	}
	if IsForwardProhibited(errors.New("普通错误")) {
		t.Fatalf("普通错误不应判定为禁止转发")
	}
	if IsForwardProhibited(nil) {
		t.Fatalf("nil 不应判定为禁止转发")
	}
}
