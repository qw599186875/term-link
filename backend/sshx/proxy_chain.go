package sshx

import (
	"fmt"
	"strings"
)

// ProxyChainOf 返回连接请求对应的代理链(最外层 → 最内层)。
// 多级链非空时优先, 否则回退旧的单代理字段 ProxySessionID。
func ProxyChainOf(req ConnectRequest) []string {
	if len(req.ProxyChain) > 0 {
		out := make([]string, 0, len(req.ProxyChain))
		for _, id := range req.ProxyChain {
			if id = strings.TrimSpace(id); id != "" {
				out = append(out, id)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if id := strings.TrimSpace(req.ProxySessionID); id != "" {
		return []string{id}
	}
	return nil
}

// ValidateProxyChain 校验代理链的合法性:
//   - 禁止把当前会话自身加入代理链;
//   - 禁止链内出现重复的代理会话;
//   - 禁止沿各会话配置的最内层代理递归解析时形成循环(如 A → B → A)。
//
// upstreamOf 返回指定会话自身的有效代理链(未配置时返回空), 由调用方从会话列表构建。
// 校验通过返回 nil; 失败时错误信息中包含具体的冲突路径。
func ValidateProxyChain(selfID string, chain []string, upstreamOf func(sessionID string) []string) error {
	seen := make(map[string]bool, len(chain))
	entries := make([]string, 0, len(chain))
	for _, raw := range chain {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if selfID != "" && id == selfID {
			return fmt.Errorf("代理链不能包含当前会话自身: %s", id)
		}
		if seen[id] {
			return fmt.Errorf("代理链存在重复项: %s", id)
		}
		seen[id] = true
		entries = append(entries, id)
	}
	if len(entries) == 0 {
		return nil
	}

	// 最内层引用: 解析某会话时真正需要先建立的是它代理链的最后一级。
	innermost := func(id string) string {
		var up []string
		if selfID != "" && id == selfID {
			up = entries
		} else if upstreamOf != nil {
			up = upstreamOf(id)
		}
		for i := len(up) - 1; i >= 0; i-- {
			if v := strings.TrimSpace(up[i]); v != "" {
				return v
			}
		}
		return ""
	}

	const (
		colorWhite = iota
		colorGray
		colorBlack
	)
	color := make(map[string]int)
	// 从当前会话与代理链各节点出发遍历, 任一路径出现回边即判定成环。
	starts := make([]string, 0, len(entries)+1)
	if selfID != "" {
		starts = append(starts, selfID)
	}
	starts = append(starts, entries...)
	visiting := make([]string, 0, len(entries)+2)

	var walk func(node string) error
	walk = func(node string) error {
		color[node] = colorGray
		visiting = append(visiting, node)
		if next := innermost(node); next != "" {
			switch color[next] {
			case colorGray:
				idx := 0
				for i, v := range visiting {
					if v == next {
						idx = i
						break
					}
				}
				cycle := append(append([]string(nil), visiting[idx:]...), next)
				return fmt.Errorf("代理链存在循环引用: %s", strings.Join(cycle, " → "))
			case colorWhite:
				if err := walk(next); err != nil {
					return err
				}
			}
		}
		visiting = visiting[:len(visiting)-1]
		color[node] = colorBlack
		return nil
	}
	for _, start := range starts {
		if start == "" || color[start] != colorWhite {
			continue
		}
		visiting = visiting[:0]
		if err := walk(start); err != nil {
			return err
		}
	}
	return nil
}
