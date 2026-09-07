package store

import (
	"crypto/rand"
	"fmt"
	"strings"
	"time"
)

// NormalizeFolderPath 规范化文件夹路径: 去首尾 "/", 空则返回根 "/"。
// 例: "系统/维护" -> "/系统/维护", "" -> "/"。
func NormalizeFolderPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "/")
	if p == "" {
		return "/"
	}
	return "/" + p
}

// IsSameOrChild 判断 path 是否等于 parent 或是其子孙。
func IsSameOrChild(path, parent string) bool {
	path = strings.TrimSuffix(NormalizeFolderPath(path), "/")
	parent = strings.TrimSuffix(NormalizeFolderPath(parent), "/")
	if parent == "" {
		return true
	}
	return path == parent || strings.HasPrefix(path, parent+"/")
}

// upsertById 按 id 新增或更新并返回新增标志。
func upsertById[T any](list []T, item T, getId func(T) string) ([]T, bool) {
	id := getId(item)
	for i := range list {
		if getId(list[i]) == id {
			list[i] = item
			return list, false
		}
	}
	return append(list, item), true
}

// removeById 删除指定 id 并返回是否命中。
func removeById[T any](list []T, id string, getId func(T) string) ([]T, bool) {
	for i := range list {
		if getId(list[i]) == id {
			return append(list[:i:i], list[i+1:]...), true
		}
	}
	return list, false
}

// cloneStrings 复制字符串切片。
func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	return append([]string(nil), in...)
}

// NewID 生成 RFC4122 v4 风格随机 uuid(后端还原重建/避让重命名时为新对象生成 id)。
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("x-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
