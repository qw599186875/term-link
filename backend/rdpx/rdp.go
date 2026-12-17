// Package rdpx RDP 连接: Windows 通过 cmdkey 写入凭据并拉起系统 mstsc.exe,
// 其他平台返回不支持提示。
//
// 参数全部落在会话 extra["rdp"](JSON) 中, 由本文件统一解析为 Options,
// 再由 buildRdp() 逐项写入临时 .rdp 文件(键值映射见 docs/临时/需求细化-20261217.md §REQ-06)。
package rdpx

import (
	"encoding/json"
	"fmt"
	"strings"
)

// 屏幕模式(screen mode id:i)。
const (
	ScreenModeWindow   = 1 // 窗口
	ScreenModeFull     = 2 // 全屏
)

// 音频模式(audiomode:i)。
const (
	AudioModeLocal    = 0 // 在本机播放
	AudioModeRemote   = 1 // 在远程会话播放
	AudioModeDisabled = 2 // 不播放
)

// 网关使用方式(gatewayusagemethod:i)。
const (
	GatewayUsageNever  = 0 // 从不(直连)
	GatewayUsageAlways = 1 // 始终使用网关
	GatewayUsageAuto   = 2 // 自动检测
)

// 网关凭据来源(gatewaycredentialssource:i)。
const (
	GatewayCredentialSession = 0 // 复用会话凭据
	GatewayCredentialCustom  = 1 // 单独用户名密码
)

// 身份验证级别(authentication level:i)。
const (
	AuthLevelConnect     = 0 // 连接但不断开
	AuthLevelNoConnect   = 1 // 需要认证
	AuthLevelMITM        = 2 // 中间人防护
)

// Options RDP 显示/本地资源/体验/网关/高级参数, 与 .rdp 键值一一对应。
type Options struct {
	// 登录域(domain:s 与 cmdkey 用户名前缀; 留空为本地账号)
	Domain string `json:"domain"`
	// 显示
	ScreenMode        int  `json:"screenMode"`        // 1 窗口 / 2 全屏
	DesktopWidth      int  `json:"desktopWidth"`      // 窗口分辨率宽
	DesktopHeight     int  `json:"desktopHeight"`     // 窗口分辨率高
	UseMultimon       bool `json:"useMultimon"`       // use multimon:i
	SessionBPP        int  `json:"sessionBpp"`        // 16/24/32
	SmartSizing       bool `json:"smartSizing"`       // smart sizing:i
	DynamicResolution bool `json:"dynamicResolution"` // dynamic resolution:i
	// 本地资源
	RedirectClipboard bool   `json:"redirectClipboard"` // redirectclipboard:i
	RedirectPrinters  bool   `json:"redirectPrinters"`  // redirectprinters:i
	DriveStoreDirect  string `json:"driveStoreDirect"`  // drivestoredirect:s: "*" 或 "C:;D:"
	AudioMode         int    `json:"audioMode"`         // audiomode:i 0/1/2
	AudioCaptureMode  int    `json:"audioCaptureMode"`  // audiocapturemode:i 0/1
	// 体验
	AutoReconnection   bool `json:"autoReconnection"`   // autoreconnection enabled:i
	BitmapCachePersist bool `json:"bitmapCachePersist"` // bitmapcachepersistenable:i
	DisableWallpaper   bool `json:"disableWallpaper"`   // disable wallpaper:i
	AllowFontSmoothing bool `json:"allowFontSmoothing"` // allow font smoothing:i
	AllowDesktopComp   bool `json:"allowDesktopComp"`   // allow desktop composition:i
	DisableWindowDrag  bool `json:"disableWindowDrag"`  // disable full window drag:i
	DisableMenuAnims   bool `json:"disableMenuAnims"`   // disable menu anims:i
	DisableThemes      bool `json:"disableThemes"`      // disable themes:i
	// 网关(RD 网关)
	GatewayHostname   string `json:"gatewayHostname"`   // gatewayhostname:s
	GatewayUsage      int    `json:"gatewayUsage"`      // gatewayusagemethod:i 0/1/2
	GatewayCredSource int    `json:"gatewayCredSource"` // gatewaycredentialssource:i 0/1
	GatewayUsername   string `json:"gatewayUsername"`   // gatewayusername:s(单独凭据时)
	GatewayPassword   string `json:"gatewayPassword"`   // 仅内存传递, 不落盘不写 .rdp
	// 高级
	AdministrativeSession bool   `json:"administrativeSession"` // administrative session:i
	AlternateShell        string `json:"alternateShell"`        // alternate shell:s
	ShellWorkingDir       string `json:"shellWorkingDir"`       // shell working directory:s
	EnableCredSSP         bool   `json:"enableCredssp"`         // enablecredsspsupport:i
	AuthLevel             int    `json:"authLevel"`             // authentication level:i 0/1/2
}

// Request RDP 连接参数(来源: RDP 会话配置)。
type Request struct {
	Host       string  `json:"host"`
	Port       int     `json:"port"`
	Username   string  `json:"username"`
	Password   string  `json:"password"`
	Domain     string  `json:"domain"`
	Fullscreen bool    `json:"fullscreen"`
	Options    Options `json:"options"`
}

// DefaultOptions 旧配置(extra 无 rdp 键)与缺省字段的默认值:
// 窗口 1280×800、32 位、剪贴板开、自动重连开, 其余沿用原 .rdp 模板。
func DefaultOptions() Options {
	return Options{
		ScreenMode:         ScreenModeWindow,
		DesktopWidth:       1280,
		DesktopHeight:      800,
		SessionBPP:         32,
		RedirectClipboard:  true,
		RedirectPrinters:   false,
		AudioMode:          AudioModeLocal,
		AutoReconnection:   true,
		BitmapCachePersist: false,
		DisableWallpaper:   true,
		AllowFontSmoothing: true,
		AllowDesktopComp:   true,
		DisableWindowDrag:  true,
		DisableMenuAnims:   true,
		DisableThemes:      false,
		GatewayUsage:       GatewayUsageNever,
		GatewayCredSource:  GatewayCredentialSession,
		EnableCredSSP:      true,
		AuthLevel:          AuthLevelConnect,
	}
}

// ParseOptions 从会话 extra["rdp"] 的 JSON 解析参数; 空串/非法 JSON 返回默认值。
// 由于先填默认值再反序列化, 旧会话缺少的键自动取默认值, 显式 0/false 也能生效。
func ParseOptions(raw string) Options {
	opt := DefaultOptions()
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return opt
	}
	if err := json.Unmarshal([]byte(raw), &opt); err != nil {
		return DefaultOptions()
	}
	return withDefaults(opt)
}

// EncodeOptions 把参数序列化为 JSON 存入会话 extra["rdp"]。
func EncodeOptions(opt Options) string {
	opt = withDefaults(opt)
	b, err := json.Marshal(opt)
	if err != nil {
		return ""
	}
	return string(b)
}

// withDefaults 校正越界/非法枚举值, 避免生成 mstsc 不认识的 .rdp。
func withDefaults(opt Options) Options {
	if opt.ScreenMode != ScreenModeWindow && opt.ScreenMode != ScreenModeFull {
		opt.ScreenMode = ScreenModeWindow
	}
	if opt.DesktopWidth < 200 || opt.DesktopWidth > 8192 {
		opt.DesktopWidth = 1280
	}
	if opt.DesktopHeight < 200 || opt.DesktopHeight > 8192 {
		opt.DesktopHeight = 800
	}
	if opt.SessionBPP != 16 && opt.SessionBPP != 24 && opt.SessionBPP != 32 {
		opt.SessionBPP = 32
	}
	if opt.AudioMode != AudioModeLocal && opt.AudioMode != AudioModeRemote && opt.AudioMode != AudioModeDisabled {
		opt.AudioMode = AudioModeLocal
	}
	if opt.AudioCaptureMode != 0 && opt.AudioCaptureMode != 1 {
		opt.AudioCaptureMode = 0
	}
	if opt.GatewayUsage != GatewayUsageNever && opt.GatewayUsage != GatewayUsageAlways && opt.GatewayUsage != GatewayUsageAuto {
		opt.GatewayUsage = GatewayUsageNever
	}
	if opt.GatewayCredSource != GatewayCredentialSession && opt.GatewayCredSource != GatewayCredentialCustom {
		opt.GatewayCredSource = GatewayCredentialSession
	}
	if opt.AuthLevel < 0 || opt.AuthLevel > 2 {
		opt.AuthLevel = AuthLevelConnect
	}
	opt.Domain = strings.TrimSpace(opt.Domain)
	opt.DriveStoreDirect = strings.TrimSpace(opt.DriveStoreDirect)
	opt.GatewayHostname = strings.TrimSpace(opt.GatewayHostname)
	opt.GatewayUsername = strings.TrimSpace(opt.GatewayUsername)
	opt.AlternateShell = strings.TrimSpace(opt.AlternateShell)
	opt.ShellWorkingDir = strings.TrimSpace(opt.ShellWorkingDir)
	return opt
}

// CredName 返回 cmdkey 凭据目标名: mstsc 只识别 TERMSRV/<host> 形式才能免密登录。
func CredName(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return "TERMSRV/TermLink_RDP"
	}
	return "TERMSRV/" + host
}

// b2i bool 转 .rdp 的 0/1。
func b2i(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// buildRdp 生成临时 .rdp 内容(逐项对应 §REQ-06 映射表)。
// 注意: 绝不写入密码(密码仅经 cmdkey 保存), 网关密码也不落盘。
func buildRdp(req Request, host string, port int) string {
	opt := withDefaults(req.Options)
	if req.Fullscreen {
		// 兼容旧调用: 只传了 Fullscreen 布尔时按全屏处理
		opt.ScreenMode = ScreenModeFull
	}
	var b strings.Builder
	line := func(kv string) {
		b.WriteString(kv)
		b.WriteString("\r\n")
	}
	line(fmt.Sprintf("full address:s:%s:%d", host, port))
	if req.Username != "" {
		line("username:s:" + req.Username)
	}
	domain := strings.TrimSpace(req.Domain)
	if domain == "" {
		domain = opt.Domain
	}
	if domain != "" {
		line("domain:s:" + domain)
	}
	line(fmt.Sprintf("screen mode id:i:%d", opt.ScreenMode))
	line(fmt.Sprintf("use multimon:i:%s", b2i(opt.UseMultimon)))
	line(fmt.Sprintf("desktopwidth:i:%d", opt.DesktopWidth))
	line(fmt.Sprintf("desktopheight:i:%d", opt.DesktopHeight))
	line(fmt.Sprintf("session bpp:i:%d", opt.SessionBPP))
	line(fmt.Sprintf("smart sizing:i:%s", b2i(opt.SmartSizing)))
	line(fmt.Sprintf("dynamic resolution:i:%s", b2i(opt.DynamicResolution)))
	// 本地资源
	line(fmt.Sprintf("redirectclipboard:i:%s", b2i(opt.RedirectClipboard)))
	line(fmt.Sprintf("redirectprinters:i:%s", b2i(opt.RedirectPrinters)))
	line("drivestoredirect:s:" + opt.DriveStoreDirect)
	line(fmt.Sprintf("audiomode:i:%d", opt.AudioMode))
	line(fmt.Sprintf("audiocapturemode:i:%d", opt.AudioCaptureMode))
	// 体验
	line(fmt.Sprintf("autoreconnection enabled:i:%s", b2i(opt.AutoReconnection)))
	line(fmt.Sprintf("bitmapcachepersistenable:i:%s", b2i(opt.BitmapCachePersist)))
	line(fmt.Sprintf("disable wallpaper:i:%s", b2i(opt.DisableWallpaper)))
	line(fmt.Sprintf("allow font smoothing:i:%s", b2i(opt.AllowFontSmoothing)))
	line(fmt.Sprintf("allow desktop composition:i:%s", b2i(opt.AllowDesktopComp)))
	line(fmt.Sprintf("disable full window drag:i:%s", b2i(opt.DisableWindowDrag)))
	line(fmt.Sprintf("disable menu anims:i:%s", b2i(opt.DisableMenuAnims)))
	line(fmt.Sprintf("disable themes:i:%s", b2i(opt.DisableThemes)))
	// 网关
	if opt.GatewayHostname != "" {
		line("gatewayhostname:s:" + opt.GatewayHostname)
	}
	line(fmt.Sprintf("gatewayusagemethod:i:%d", opt.GatewayUsage))
	line(fmt.Sprintf("gatewaycredentialssource:i:%d", opt.GatewayCredSource))
	if opt.GatewayUsername != "" {
		line("gatewayusername:s:" + opt.GatewayUsername)
	}
	// 高级
	line(fmt.Sprintf("administrative session:i:%s", b2i(opt.AdministrativeSession)))
	line("alternate shell:s:" + opt.AlternateShell)
	line("shell working directory:s:" + opt.ShellWorkingDir)
	line(fmt.Sprintf("enablecredsspsupport:i:%s", b2i(opt.EnableCredSSP)))
	line(fmt.Sprintf("authentication level:i:%d", opt.AuthLevel))
	// 有密码时由 cmdkey 提供凭据, 不再弹凭据框; 无密码时弹框
	if req.Password != "" {
		line("prompt for credentials:i:0")
	} else {
		line("prompt for credentials:i:1")
	}
	return b.String()
}
