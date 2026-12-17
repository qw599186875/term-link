package rdpx

import (
	"strings"
	"testing"
)

// TestParseOptionsDefaults 空串/非法 JSON/缺省字段都回落到默认值(旧会话兼容)。
func TestParseOptionsDefaults(t *testing.T) {
	for _, raw := range []string{"", "  ", "{bad", "{}"} {
		opt := ParseOptions(raw)
		if opt.ScreenMode != ScreenModeWindow || opt.DesktopWidth != 1280 || opt.DesktopHeight != 800 {
			t.Fatalf("默认显示参数不符: %+v", opt)
		}
		if opt.SessionBPP != 32 || !opt.RedirectClipboard || !opt.AutoReconnection {
			t.Fatalf("默认资源/体验参数不符: %+v", opt)
		}
		if opt.GatewayUsage != GatewayUsageNever || !opt.EnableCredSSP {
			t.Fatalf("默认网关/高级参数不符: %+v", opt)
		}
	}
}

// TestParseOptionsPartialOverride 只写部分字段时, 未写字段保持默认, 显式 0/false 生效。
func TestParseOptionsPartialOverride(t *testing.T) {
	opt := ParseOptions(`{"screenMode":2,"desktopWidth":1600,"desktopHeight":900,"redirectClipboard":false,"audioMode":2,"authLevel":2}`)
	if opt.ScreenMode != ScreenModeFull || opt.DesktopWidth != 1600 || opt.DesktopHeight != 900 {
		t.Fatalf("显示参数解析错误: %+v", opt)
	}
	if opt.RedirectClipboard {
		t.Fatalf("显式 false 未生效")
	}
	if !opt.AutoReconnection || opt.SessionBPP != 32 {
		t.Fatalf("未写字段应保持默认: %+v", opt)
	}
	if opt.AudioMode != AudioModeDisabled || opt.AuthLevel != 2 {
		t.Fatalf("音频/认证级别解析错误: %+v", opt)
	}
}

// TestParseOptionsInvalidEnum 越界值校正为安全默认。
func TestParseOptionsInvalidEnum(t *testing.T) {
	opt := withDefaults(Options{ScreenMode: 9, DesktopWidth: 99999, DesktopHeight: 1, SessionBPP: 8, AudioMode: 7, AuthLevel: 5, GatewayUsage: 9})
	if opt.ScreenMode != ScreenModeWindow || opt.DesktopWidth != 1280 || opt.DesktopHeight != 800 {
		t.Fatalf("显示参数未校正: %+v", opt)
	}
	if opt.SessionBPP != 32 || opt.AudioMode != AudioModeLocal || opt.AuthLevel != 0 || opt.GatewayUsage != GatewayUsageNever {
		t.Fatalf("枚举未校正: %+v", opt)
	}
}

// TestEncodeOptionsRoundTrip 编码后再解析得到一致参数。
func TestEncodeOptionsRoundTrip(t *testing.T) {
	src := DefaultOptions()
	src.ScreenMode = ScreenModeFull
	src.DesktopWidth = 1920
	src.DesktopHeight = 1080
	src.UseMultimon = true
	src.DriveStoreDirect = "C:;D:"
	src.GatewayHostname = "gw.example.com"
	src.GatewayUsage = GatewayUsageAlways
	if got := ParseOptions(EncodeOptions(src)); got != src {
		t.Fatalf("往返不一致:\nwant=%+v\ngot =%+v", src, got)
	}
}

// TestBuildRdpKeyMapping 校验 .rdp 键值映射表逐项输出正确。
func TestBuildRdpKeyMapping(t *testing.T) {
	opt := DefaultOptions()
	opt.ScreenMode = ScreenModeFull
	opt.DesktopWidth = 1600
	opt.DesktopHeight = 900
	opt.UseMultimon = true
	opt.SessionBPP = 24
	opt.SmartSizing = true
	opt.DynamicResolution = true
	opt.RedirectClipboard = false
	opt.RedirectPrinters = true
	opt.DriveStoreDirect = "C:;D:"
	opt.AudioMode = AudioModeRemote
	opt.AudioCaptureMode = 1
	opt.AutoReconnection = false
	opt.BitmapCachePersist = true
	opt.DisableWallpaper = false
	opt.AllowFontSmoothing = false
	opt.AllowDesktopComp = false
	opt.DisableWindowDrag = false
	opt.DisableMenuAnims = false
	opt.DisableThemes = true
	opt.GatewayHostname = "gw.local"
	opt.GatewayUsage = GatewayUsageAuto
	opt.GatewayCredSource = GatewayCredentialCustom
	opt.GatewayUsername = "gwuser"
	opt.GatewayPassword = "gw-secret-never-write"
	opt.AdministrativeSession = true
	opt.AlternateShell = `C:\cmd.exe`
	opt.ShellWorkingDir = `C:\Windows`
	opt.EnableCredSSP = false
	opt.AuthLevel = 2

	req := Request{Host: "10.0.0.8", Port: 3390, Username: "Administrator", Password: "p@ss-never-write", Domain: "CORP", Options: opt}
	out := buildRdp(req, req.Host, req.Port)

	want := []string{
		"full address:s:10.0.0.8:3390",
		"username:s:Administrator",
		"domain:s:CORP",
		"screen mode id:i:2",
		"use multimon:i:1",
		"desktopwidth:i:1600",
		"desktopheight:i:900",
		"session bpp:i:24",
		"smart sizing:i:1",
		"dynamic resolution:i:1",
		"redirectclipboard:i:0",
		"redirectprinters:i:1",
		"drivestoredirect:s:C:;D:",
		"audiomode:i:1",
		"audiocapturemode:i:1",
		"autoreconnection enabled:i:0",
		"bitmapcachepersistenable:i:1",
		"disable wallpaper:i:0",
		"allow font smoothing:i:0",
		"allow desktop composition:i:0",
		"disable full window drag:i:0",
		"disable menu anims:i:0",
		"disable themes:i:1",
		"gatewayhostname:s:gw.local",
		"gatewayusagemethod:i:2",
		"gatewaycredentialssource:i:1",
		"gatewayusername:s:gwuser",
		"administrative session:i:1",
		`alternate shell:s:C:\cmd.exe`,
		`shell working directory:s:C:\Windows`,
		"enablecredsspsupport:i:0",
		"authentication level:i:2",
		"prompt for credentials:i:0",
	}
	for _, kv := range want {
		if !strings.Contains(out, kv+"\r\n") {
			t.Errorf("缺少键值行: %s", kv)
		}
	}
	if strings.Contains(out, "p@ss-never-write") || strings.Contains(out, "gw-secret-never-write") {
		t.Fatalf(".rdp 内容泄漏了密码")
	}
}

// TestBuildRdpNoPasswordPrompts 无密码时交给 mstsc 弹凭据框; 旧 Fullscreen 兼容。
func TestBuildRdpNoPasswordPrompts(t *testing.T) {
	out := buildRdp(Request{Host: "h", Port: 3389, Fullscreen: true}, "h", 3389)
	if !strings.Contains(out, "prompt for credentials:i:1") {
		t.Fatalf("无密码时应提示凭据框: %s", out)
	}
	if !strings.Contains(out, "screen mode id:i:2") {
		t.Fatalf("Fullscreen 兼容位未生效: %s", out)
	}
	if strings.Contains(out, "username:s:") || strings.Contains(out, "domain:s:") {
		t.Fatalf("空用户名/域不应输出: %s", out)
	}
}

// TestCredName 凭据目标名必须是 mstsc 识别的 TERMSRV/<host> 形式。
func TestCredName(t *testing.T) {
	if got := CredName(" 10.0.0.8 "); got != "TERMSRV/10.0.0.8" {
		t.Fatalf("CredName=%q", got)
	}
	if got := CredName(""); got != "TERMSRV/TermLink_RDP" {
		t.Fatalf("空主机 CredName=%q", got)
	}
}
