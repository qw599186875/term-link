package aix

import "encoding/json"

// 能力包工具名(宿主内置工具: 能力目录来自能力注册表, 能力本身由来源插件执行)。
const (
	CapabilityListToolName     = "capabilities_list"
	CapabilityDescribeToolName = "capabilities_describe"
	CapabilityRunToolName      = "capabilities_run"
)

// capabilityListParams capabilities_list 的参数 Schema。
const capabilityListParams = `{"type":"object","properties":{"tag":{"type":"string","description":"可选：按标签过滤能力（如 notes、cleanup）；不填返回全部"}}}`

// capabilityDescribeParams capabilities_describe 的参数 Schema。
const capabilityDescribeParams = `{"type":"object","properties":{"id":{"type":"string","description":"能力包 ID（见能力目录或 capabilities_list 返回）"}},"required":["id"]}`

// capabilityRunParams capabilities_run 的参数 Schema。
const capabilityRunParams = `{"type":"object","properties":{"id":{"type":"string","description":"能力包 ID"},"args":{"type":"object","description":"能力参数，必须符合该能力的 inputSchema"},"preview":{"type":"boolean","description":"true 表示只调用只读预览方法（不产生实际变更）；正式执行前应先用 preview=true 预览，缺省/false 为正式执行"}},"required":["id"]}`

// CapabilityTools 返回能力包发现与执行工具: capabilities_list / capabilities_describe / capabilities_run。
// 仅当存在可用能力包时由宿主追加到 SSH 助手工具列表; 能力清单按插件授权/启用状态动态提供。
func CapabilityTools() []Tool {
	return []Tool{
		{
			Type: "function",
			Function: ToolDef{
				Name:        CapabilityListToolName,
				Description: "列出当前可用的能力包（由用户已启用的本机插件提供）。返回每个能力包的 id、名称、描述、风险等级、是否支持预览与标签；可按 tag 过滤。",
				Parameters:  json.RawMessage(capabilityListParams),
			},
		},
		{
			Type: "function",
			Function: ToolDef{
				Name:        CapabilityDescribeToolName,
				Description: "查看指定能力包的完整声明：说明、风险等级、是否支持预览、参数 inputSchema 与来源插件。执行能力前用本工具确认参数格式。",
				Parameters:  json.RawMessage(capabilityDescribeParams),
			},
		},
		{
			Type: "function",
			Function: ToolDef{
				Name:        CapabilityRunToolName,
				Description: "预览或执行一个能力包（在本机插件进程中执行，不在 SSH 服务器上执行）。preview=true 只调用只读预览方法并返回预览结果，不改动任何数据；preview=false 或省略为正式执行。对支持预览的能力，正式执行前应先用 preview=true 预览并向用户说明。建议模式只自动执行 read 能力；标准模式 read/write 直接执行，destructive 能力需用户二次确认。",
				Parameters:  json.RawMessage(capabilityRunParams),
			},
		},
	}
}
