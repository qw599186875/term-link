package serversx

import (
	"path"
	"path/filepath"
	"strings"
)

// resolveUnder 将客户端/用户给出的相对路径映射到根目录下, 禁止路径逃逸。
// 返回绝对路径; 空路径与 "." 都映射为根目录本身。
func resolveUnder(root, name string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	clean := path.Clean("/" + name)
	rel := strings.TrimPrefix(clean, "/")
	// 拒绝带盘符/ADS 冒号的片段(如 C:/Windows、file.txt:stream)
	for _, seg := range strings.Split(rel, "/") {
		if strings.Contains(seg, ":") {
			return "", errPathEscape
		}
	}
	if rel == "" || rel == "." {
		return absRoot, nil
	}
	full := filepath.Join(absRoot, filepath.FromSlash(rel))
	absFull, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	// 统一大小写后比较, 兼容 Windows 盘符/大小写差异
	prefix := strings.ToLower(absRoot) + string(filepath.Separator)
	if strings.ToLower(absFull) != strings.ToLower(absRoot) &&
		!strings.HasPrefix(strings.ToLower(absFull), prefix) {
		return "", errPathEscape
	}
	return absFull, nil
}

// errPathEscape 路径越界错误。
var errPathEscape = &pathError{"路径超出根目录"}

type pathError struct{ s string }

func (e *pathError) Error() string { return e.s }
