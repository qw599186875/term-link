package serversx

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// cronExpr 解析后的定时表达式: 支持 @every <duration> 与标准 5 段 cron。
type cronExpr struct {
	every   time.Duration
	months  uint64
	dom     uint64
	dow     uint64
	hours   uint64
	mins    uint64
	domStar bool
	dowStar bool
}

// 常用别名(与 Vixie cron 一致)。
var cronAliases = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
}

// parseCronExpr 解析调度表达式。
func parseCronExpr(spec string) (*cronExpr, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, errors.New("调度表达式为空")
	}
	if strings.HasPrefix(spec, "@every ") {
		d, err := time.ParseDuration(strings.TrimSpace(strings.TrimPrefix(spec, "@every ")))
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("无效的 @every 周期: %q", spec)
		}
		return &cronExpr{every: d}, nil
	}
	if repl, ok := cronAliases[strings.ToLower(spec)]; ok {
		spec = repl
	}
	fields := strings.Fields(spec)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron 表达式需要 5 段(分 时 日 月 周), 实际 %d 段: %q", len(fields), spec)
	}
	e := &cronExpr{}
	var err error
	if e.mins, _, err = parseCronField(fields[0], 0, 59); err != nil {
		return nil, fmt.Errorf("分钟字段错误: %v", err)
	}
	if e.hours, _, err = parseCronField(fields[1], 0, 23); err != nil {
		return nil, fmt.Errorf("小时字段错误: %v", err)
	}
	if e.dom, e.domStar, err = parseCronField(fields[2], 1, 31); err != nil {
		return nil, fmt.Errorf("日字段错误: %v", err)
	}
	if e.months, _, err = parseCronField(fields[3], 1, 12); err != nil {
		return nil, fmt.Errorf("月字段错误: %v", err)
	}
	if e.dow, e.dowStar, err = parseCronField(fields[4], 0, 7); err != nil {
		return nil, fmt.Errorf("周字段错误: %v", err)
	}
	// 周字段 7 等价 0(周日)
	if e.dow&(1<<7) != 0 {
		e.dow |= 1
		e.dow &^= 1 << 7
	}
	return e, nil
}

// parseCronField 解析单个字段, 支持 *、*/step、a-b、a-b/step、逗号列表。
func parseCronField(field string, min, max int) (uint64, bool, error) {
	var bits uint64
	star := false
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, false, errors.New("存在空项")
		}
		rangePart, stepStr, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepStr)
			if err != nil || n <= 0 {
				return 0, false, fmt.Errorf("步长无效: %q", part)
			}
			step = n
		}
		var lo, hi int
		switch {
		case rangePart == "*":
			lo, hi = min, max
			if !hasStep {
				star = true
			}
		case strings.Contains(rangePart, "-"):
			a, b, ok := strings.Cut(rangePart, "-")
			if !ok {
				return 0, false, fmt.Errorf("范围无效: %q", part)
			}
			var e1, e2 error
			lo, e1 = strconv.Atoi(a)
			hi, e2 = strconv.Atoi(b)
			if e1 != nil || e2 != nil || lo > hi {
				return 0, false, fmt.Errorf("范围无效: %q", part)
			}
		default:
			n, err := strconv.Atoi(rangePart)
			if err != nil {
				return 0, false, fmt.Errorf("数值无效: %q", part)
			}
			lo, hi = n, n
			if hasStep {
				hi = max
			}
		}
		if lo < min || hi > max {
			return 0, false, fmt.Errorf("超出范围 %d-%d: %q", min, max, part)
		}
		for v := lo; v <= hi; v += step {
			bits |= 1 << uint(v)
		}
	}
	if bits == 0 {
		return 0, false, errors.New("未匹配任何取值")
	}
	return bits, star, nil
}

// dayMatch 判断日期是否命中(日与周同时受限时按 Vixie 规则取或)。
func (e *cronExpr) dayMatch(t time.Time) bool {
	domOk := e.domStar || e.dom&(1<<uint(t.Day())) != 0
	dowOk := e.dowStar || e.dow&(1<<uint(int(t.Weekday()))) != 0
	if e.domStar && e.dowStar {
		return true
	}
	if e.domStar {
		return dowOk
	}
	if e.dowStar {
		return domOk
	}
	return domOk || dowOk
}

// next 返回严格晚于 t 的下一次执行时间; 5 年内无匹配返回零值。
func (e *cronExpr) next(t time.Time) time.Time {
	if e.every > 0 {
		return t.Add(e.every)
	}
	loc := t.Location()
	cur := t.Truncate(time.Minute).Add(time.Minute)
	limit := cur.AddDate(5, 0, 0)
	for cur.Before(limit) {
		if e.months&(1<<uint(cur.Month())) == 0 {
			cur = time.Date(cur.Year(), cur.Month()+1, 1, 0, 0, 0, 0, loc)
			continue
		}
		if !e.dayMatch(cur) {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day()+1, 0, 0, 0, 0, loc)
			continue
		}
		if e.hours&(1<<uint(cur.Hour())) == 0 {
			cur = time.Date(cur.Year(), cur.Month(), cur.Day(), cur.Hour()+1, 0, 0, 0, loc)
			continue
		}
		if e.mins&(1<<uint(cur.Minute())) == 0 {
			cur = cur.Add(time.Minute)
			continue
		}
		return cur
	}
	return time.Time{}
}
