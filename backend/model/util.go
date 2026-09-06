package model

import "time"

// NowISO 返回当前 UTC 时间的 ISO8601 字符串。
func NowISO() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05Z07:00")
}

// NowUnix 返回当前 Unix 秒。
func NowUnix() uint64 {
	return uint64(time.Now().Unix())
}
