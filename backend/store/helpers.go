package store

import "strings"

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
