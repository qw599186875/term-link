package sftpdrag

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"termlink/backend/model"
)

// fakeFS 内存假远端文件系统, 用于清单枚举与 COM 流测试。
type fakeFS struct {
	entries  map[string]*model.FileEntry
	children map[string][]model.FileEntry
	files    map[string][]byte
	openErr  error
	opens    []string
}

func newFakeFS() *fakeFS {
	return &fakeFS{
		entries:  make(map[string]*model.FileEntry),
		children: make(map[string][]model.FileEntry),
		files:    make(map[string][]byte),
	}
}

func (f *fakeFS) addEntry(connID, remotePath, name string, isDir bool, size int64, mod string) *model.FileEntry {
	e := &model.FileEntry{
		Name:     name,
		Path:     remotePath,
		IsDir:    isDir,
		Size:     uint64(size),
		Modified: mod,
	}
	f.entries[remotePath] = e
	return e
}

func (f *fakeFS) addChild(parentPath string, child *model.FileEntry) {
	f.children[parentPath] = append(f.children[parentPath], *child)
}

func (f *fakeFS) Stat(connID, remotePath string) (*model.FileEntry, error) {
	e, ok := f.entries[remotePath]
	if !ok {
		return nil, errors.New("not found")
	}
	cp := *e
	return &cp, nil
}

func (f *fakeFS) ListDir(connID, remotePath string) ([]model.FileEntry, error) {
	if list, ok := f.children[remotePath]; ok {
		out := make([]model.FileEntry, len(list))
		copy(out, list)
		return out, nil
	}
	// 已登记目录但无子项 = 空目录
	if e, ok := f.entries[remotePath]; ok && e.IsDir {
		return []model.FileEntry{}, nil
	}
	return nil, errors.New("dir not found")
}

func (f *fakeFS) Open(connID, remotePath string) (io.ReadSeekCloser, error) {
	f.opens = append(f.opens, remotePath)
	if f.openErr != nil {
		return nil, f.openErr
	}
	data, ok := f.files[remotePath]
	if !ok {
		return nil, errors.New("file not found")
	}
	return &nopReadSeekCloser{Reader: bytes.NewReader(data)}, nil
}

type nopReadSeekCloser struct {
	*bytes.Reader
}

func (n *nopReadSeekCloser) Close() error { return nil }

func TestBuildManifestSingleFile(t *testing.T) {
	fs := newFakeFS()
	fs.addEntry("c1", "/tmp/a.txt", "a.txt", false, 12, "2026-01-02T03:04:05Z")

	m, err := BuildManifest(fs, "c1", "/tmp/a.txt", "a.txt")
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	if m.RootName != "a.txt" || m.FileCount != 1 || m.DirCount != 0 || m.TotalBytes != 12 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if len(m.Entries) != 1 {
		t.Fatalf("entries len=%d", len(m.Entries))
	}
	e := m.Entries[0]
	if e.RelPath != "a.txt" || e.RemotePath != "/tmp/a.txt" || e.IsDir || e.Size != 12 {
		t.Fatalf("unexpected entry: %+v", e)
	}
	if !e.ModTime.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("modtime=%v", e.ModTime)
	}
}

func TestBuildManifestDirectoryTree(t *testing.T) {
	fs := newFakeFS()
	mod := "2026-02-03T04:05:06Z"
	root := fs.addEntry("c1", "/proj", "proj", true, 0, mod)
	a := fs.addEntry("c1", "/proj/a.txt", "a.txt", false, 5, mod)
	empty := fs.addEntry("c1", "/proj/empty", "empty", true, 0, mod)
	sub := fs.addEntry("c1", "/proj/sub", "sub", true, 0, mod)
	b := fs.addEntry("c1", "/proj/sub/b.txt", "b.txt", false, 7, mod)
	link := fs.addEntry("c1", "/proj/link.txt", "link.txt", false, 3, mod)
	link.IsSymlink = true
	link.LinkIsDir = false
	linkDir := fs.addEntry("c1", "/proj/linkdir", "linkdir", false, 0, mod)
	linkDir.IsSymlink = true
	linkDir.LinkIsDir = true
	broken := fs.addEntry("c1", "/proj/broken", "broken", false, 0, mod)
	broken.IsSymlink = true
	broken.LinkBroken = true

	_ = root
	fs.addChild("/proj", a)
	fs.addChild("/proj", empty)
	fs.addChild("/proj", sub)
	fs.addChild("/proj", link)
	fs.addChild("/proj", linkDir)
	fs.addChild("/proj", broken)
	fs.addChild("/proj/sub", b)

	m, err := BuildManifest(fs, "c1", "/proj", "proj")
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	if m.RootName != "proj" || m.FileCount != 3 || m.DirCount != 3 || m.TotalBytes != 15 {
		t.Fatalf("unexpected counts: %+v", m)
	}
	// 期望顺序: 根目录, a.txt, empty, sub, sub\b.txt, link.txt
	got := make([]string, 0, len(m.Entries))
	for _, e := range m.Entries {
		got = append(got, e.RelPath)
	}
	want := []string{"proj", `proj\a.txt`, `proj\empty`, `proj\sub`, `proj\sub\b.txt`, `proj\link.txt`}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("entry paths = %v, want %v", got, want)
	}
	if !m.Entries[0].IsDir || !m.Entries[2].IsDir || !m.Entries[3].IsDir {
		t.Fatalf("directory flags wrong: %+v", m.Entries)
	}
	if m.Entries[4].Size != 7 || m.Entries[4].RemotePath != "/proj/sub/b.txt" {
		t.Fatalf("sub file entry wrong: %+v", m.Entries[4])
	}
}

func TestBuildManifestRootSymlinkDir(t *testing.T) {
	fs := newFakeFS()
	link := fs.addEntry("c1", "/linkproj", "linkproj", false, 0, "")
	link.IsSymlink = true
	link.LinkIsDir = true
	a := fs.addEntry("c1", "/real/a.txt", "a.txt", false, 4, "")
	fs.addChild("/linkproj", a)

	m, err := BuildManifest(fs, "c1", "/linkproj", "linkproj")
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	if m.DirCount != 1 || m.FileCount != 1 || m.Entries[0].RelPath != "linkproj" || m.Entries[1].RelPath != `linkproj\a.txt` {
		t.Fatalf("unexpected manifest: %+v", m)
	}
}

func TestBuildManifestErrors(t *testing.T) {
	fs := newFakeFS()
	broken := fs.addEntry("c1", "/broken", "broken", false, 0, "")
	broken.IsSymlink = true
	broken.LinkBroken = true
	if _, err := BuildManifest(fs, "c1", "/broken", "broken"); err == nil {
		t.Fatal("断链应返回错误")
	}
	if _, err := BuildManifest(fs, "c1", "/missing", "missing"); err == nil {
		t.Fatal("不存在路径应返回错误")
	}
	if _, err := BuildManifest(nil, "c1", "/x", "x"); err == nil {
		t.Fatal("nil FS 应返回错误")
	}
	if _, err := BuildManifest(fs, "", "/x", "x"); err == nil {
		t.Fatal("空连接应返回错误")
	}

	// 超长路径应被拒绝
	longName := strings.Repeat("a", 260)
	fs.addEntry("c1", "/long/"+longName, longName, false, 1, "")
	if _, err := BuildManifest(fs, "c1", "/long/"+longName, longName); err == nil {
		t.Fatal("超长名称应返回错误")
	}
}

func TestBuildManifestSanitizesWindowsNames(t *testing.T) {
	fs := newFakeFS()
	root := fs.addEntry("c1", "/d", "d", true, 0, "")
	_ = root
	bad := fs.addEntry("c1", "/d/a:b*?.txt", "a:b*?.txt", false, 1, "")
	dev := fs.addEntry("c1", "/d/CON", "CON", false, 2, "")
	trail := fs.addEntry("c1", "/d/name. ", "name. ", false, 3, "")
	fs.addChild("/d", bad)
	fs.addChild("/d", dev)
	fs.addChild("/d", trail)

	m, err := BuildManifest(fs, "c1", "/d", "d")
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	got := []string{m.Entries[1].RelPath, m.Entries[2].RelPath, m.Entries[3].RelPath}
	want := []string{`d\a_b__.txt`, `d\_CON`, `d\name`}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sanitized[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// 远端路径必须保持原始值, 用于后续读取
	if m.Entries[1].RemotePath != "/d/a:b*?.txt" {
		t.Fatalf("remote path changed: %q", m.Entries[1].RemotePath)
	}
}
