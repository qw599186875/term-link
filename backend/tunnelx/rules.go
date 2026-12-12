package tunnelx

import (
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"

	"termlink/backend/model"
)

// 分流动作。
const (
	actionProxy  = "proxy"
	actionDirect = "direct"
)

// ruleKind 单个范围分段的 host 匹配方式。
type ruleKind int

const (
	ruleAny ruleKind = iota
	ruleExact
	ruleWildcard
	ruleCIDR
)

// portRange 闭区间端口范围。
type portRange struct{ lo, hi uint16 }

// matcher 一条「代理范围」中的单个分段: host 条件 + 可选端口集合。
type matcher struct {
	kind   ruleKind
	host   string
	prefix netip.Prefix
	ports  []portRange // 空 = 所有端口
	text   string      // 原始分段文本, 仅用于日志
}

// compiledRule 编译后的分流规则。
type compiledRule struct {
	name     string
	action   string
	scope    string
	matchers []matcher
}

// ruleSet 规则快照, 运行中的隧道按值原子替换。
type ruleSet struct {
	rules []compiledRule
	def   string
}

// parseScope 解析「代理范围」表达式:
//
//	10.0.2.1:10022;192.168.1.1;192.168.5.0/24;192.168.5.6:{1-56,18080}
//
// 分段用分号/换行分隔, 单段格式 host[:portspec]; 不写端口表示所有端口。
func parseScope(scope string) ([]matcher, error) {
	segs := splitScope(scope)
	if len(segs) == 0 {
		return nil, fmt.Errorf("范围为空白")
	}
	out := make([]matcher, 0, len(segs))
	for i, seg := range segs {
		m, err := parseSegment(seg)
		if err != nil {
			return nil, fmt.Errorf("第 %d 段 %q: %w", i+1, seg, err)
		}
		out = append(out, m)
	}
	return out, nil
}

// splitScope 按分号/换行拆分并丢弃空段(容忍结尾多余分号)。
func splitScope(scope string) []string {
	s := strings.ReplaceAll(scope, "\r\n", ";")
	s = strings.ReplaceAll(s, "\n", ";")
	parts := strings.Split(s, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parseSegment 解析单个分段: host, 或 host:端口。
func parseSegment(seg string) (matcher, error) {
	host := seg
	var ports []portRange
	portSet := false
	if strings.HasPrefix(seg, "[") {
		end := strings.Index(seg, "]")
		if end < 0 {
			return matcher{}, fmt.Errorf("IPv6 地址缺少 ]")
		}
		host = seg[1:end]
		rest := seg[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") || len(rest) == 1 {
				return matcher{}, fmt.Errorf("] 之后只允许 :端口")
			}
			var err error
			if ports, err = parsePortSpec(rest[1:]); err != nil {
				return matcher{}, err
			}
			portSet = true
		}
	} else if _, err := netip.ParseAddr(seg); err == nil {
		// 纯 IP 字面量(IPv4/IPv6), 未带端口
		host = seg
	} else if i := strings.LastIndex(seg, ":"); i >= 0 {
		if strings.HasSuffix(seg[:i], ":") {
			return matcher{}, fmt.Errorf("疑似 IPv6 地址, 请写成 [地址]:端口")
		}
		p, err := parsePortSpec(seg[i+1:])
		if err != nil {
			return matcher{}, err
		}
		host, ports, portSet = seg[:i], p, true
	}
	if strings.TrimSpace(host) == "" {
		host = "*"
	}
	m, err := compileHost(strings.ToLower(strings.TrimSpace(host)))
	if err != nil {
		return matcher{}, err
	}
	if portSet {
		m.ports = ports
	}
	m.text = seg
	return m, nil
}

// compileHost 按形态编译 host: 任意 / CIDR / 通配 / 精确。
func compileHost(host string) (matcher, error) {
	switch {
	case host == "" || host == "*":
		return matcher{kind: ruleAny, host: "*"}, nil
	case strings.Contains(host, "/"):
		p, err := netip.ParsePrefix(host)
		if err != nil {
			return matcher{}, fmt.Errorf("CIDR %q 格式错误", host)
		}
		return matcher{kind: ruleCIDR, host: p.String(), prefix: p.Masked()}, nil
	case strings.Contains(host, "*"):
		return matcher{kind: ruleWildcard, host: host}, nil
	default:
		return matcher{kind: ruleExact, host: host}, nil
	}
}

// parsePortSpec 解析端口表达式: "*" | N | A-B | {item,item...}。
func parsePortSpec(spec string) ([]portRange, error) {
	s := strings.TrimSpace(spec)
	if s == "" || s == "*" {
		return nil, nil
	}
	if strings.HasPrefix(s, "{") {
		if !strings.HasSuffix(s, "}") {
			return nil, fmt.Errorf("端口集合缺少 }")
		}
		inner := strings.TrimSpace(s[1 : len(s)-1])
		if inner == "" {
			return nil, fmt.Errorf("端口集合为空")
		}
		var out []portRange
		for _, item := range strings.Split(inner, ",") {
			r, err := parsePortItem(item)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
		return mergePortRanges(out), nil
	}
	r, err := parsePortItem(s)
	if err != nil {
		return nil, err
	}
	return []portRange{r}, nil
}

func parsePortItem(s string) (portRange, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return portRange{}, fmt.Errorf("端口项为空")
	}
	if i := strings.Index(s, "-"); i >= 0 {
		lo, err := parsePortNum(s[:i])
		if err != nil {
			return portRange{}, err
		}
		hi, err := parsePortNum(s[i+1:])
		if err != nil {
			return portRange{}, err
		}
		if lo > hi {
			return portRange{}, fmt.Errorf("端口区间 %d-%d 无效", lo, hi)
		}
		return portRange{lo, hi}, nil
	}
	n, err := parsePortNum(s)
	if err != nil {
		return portRange{}, err
	}
	return portRange{n, n}, nil
}

func parsePortNum(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("端口 %q 不是数字", s)
	}
	if n < 1 || n > 65535 {
		return 0, fmt.Errorf("端口 %d 超出 1-65535", n)
	}
	return uint16(n), nil
}

// mergePortRanges 排序并合并重叠/相邻区间, 使匹配可提前返回。
func mergePortRanges(list []portRange) []portRange {
	sort.Slice(list, func(i, j int) bool { return list[i].lo < list[j].lo })
	out := make([]portRange, 0, len(list))
	for _, r := range list {
		if n := len(out); n > 0 && uint32(r.lo) <= uint32(out[n-1].hi)+1 {
			if r.hi > out[n-1].hi {
				out[n-1].hi = r.hi
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// match 判断一次连接是否命中该分段。
func (m matcher) match(host string, port uint16) bool {
	if len(m.ports) > 0 && !portIn(m.ports, port) {
		return false
	}
	switch m.kind {
	case ruleAny:
		return true
	case ruleExact:
		return strings.EqualFold(m.host, host)
	case ruleWildcard:
		return wildcardMatch(m.host, strings.ToLower(host))
	case ruleCIDR:
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return false // 域名不做本地解析
		}
		if addr.Is4In6() {
			addr = addr.Unmap()
		}
		return m.prefix.Contains(addr)
	}
	return false
}

func portIn(list []portRange, port uint16) bool {
	for _, r := range list {
		if port >= r.lo && port <= r.hi {
			return true
		}
	}
	return false
}

// wildcardMatch 通配匹配: '*' 匹配任意长度(含 '.'), 大小写由调用方归一。
func wildcardMatch(pattern, s string) bool {
	p, i := 0, 0
	star, mark := -1, 0
	for i < len(s) {
		if p < len(pattern) && pattern[p] == s[i] {
			p++
			i++
			continue
		}
		if p < len(pattern) && pattern[p] == '*' {
			star = p
			mark = i
			p++
			continue
		}
		if star >= 0 {
			p = star + 1
			mark++
			i = mark
			continue
		}
		return false
	}
	for p < len(pattern) && pattern[p] == '*' {
		p++
	}
	return p == len(pattern)
}

// compileRules 按 SortOrder 稳定升序编译规则(先命中先用); 单条非法只跳过并回报错误。
func compileRules(list []model.ProxyRule, defaultAction string) (*ruleSet, []error) {
	rs := &ruleSet{def: normalizeAction(defaultAction)}
	if rs.def == "" {
		rs.def = actionProxy
	}
	sorted := make([]model.ProxyRule, len(list))
	copy(sorted, list)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].SortOrder < sorted[j].SortOrder })

	var errs []error
	for i, r := range sorted {
		label := ruleLabel(r)
		action := normalizeAction(r.Action)
		if action == "" {
			errs = append(errs, fmt.Errorf("第 %d 条规则 %q: 动作只能是 proxy 或 direct", i+1, label))
			continue
		}
		scope := strings.TrimSpace(r.Scope)
		if scope == "" {
			scope = legacyScope(r)
		}
		ms, err := parseScope(scope)
		if err != nil {
			errs = append(errs, fmt.Errorf("第 %d 条规则 %q: %v", i+1, label, err))
			continue
		}
		rs.rules = append(rs.rules, compiledRule{name: label, action: action, scope: scope, matchers: ms})
	}
	return rs, errs
}

func normalizeAction(action string) string {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case actionDirect:
		return actionDirect
	case "", actionProxy:
		return actionProxy
	default:
		return ""
	}
}

func ruleLabel(r model.ProxyRule) string {
	if name := strings.TrimSpace(r.Name); name != "" {
		return name
	}
	if scope := strings.TrimSpace(r.Scope); scope != "" {
		return scope
	}
	return legacyScope(r)
}

// legacyScope 把旧字段 targetHost/targetPort 还原为范围表达式。
func legacyScope(r model.ProxyRule) string {
	host := strings.TrimSpace(r.TargetHost)
	if host == "" {
		return ""
	}
	if r.TargetPort != 0 {
		return host + ":" + strconv.Itoa(int(r.TargetPort))
	}
	return host
}

// matchAction 返回命中的动作、规则名与分段文本; 未命中返回默认动作。
func matchAction(rs *ruleSet, host string, port uint16) (action, rule, segment string) {
	if rs == nil {
		return actionProxy, "", ""
	}
	for i := range rs.rules {
		r := &rs.rules[i]
		for j := range r.matchers {
			if r.matchers[j].match(host, port) {
				return r.action, r.name, r.matchers[j].text
			}
		}
	}
	return rs.def, "", ""
}

// ValidateRules 保存前校验规则, 聚合全部错误。
func ValidateRules(list []model.ProxyRule) error {
	_, errs := compileRules(list, "")
	if len(errs) == 0 {
		return nil
	}
	parts := make([]string, 0, len(errs))
	for _, err := range errs {
		parts = append(parts, err.Error())
	}
	return fmt.Errorf("分流规则有误: %s", strings.Join(parts, "; "))
}
