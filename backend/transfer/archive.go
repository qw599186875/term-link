package transfer

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// tarGzDir 把 srcDir 下的内容打包为 tar.gz。包内条目以相对路径开头(不含根目录名),
// 解包时直接铺到目标目录。目录软链接跳过(避免环), 文件软链接按目标内容打包。
// onProgress 按已打包字节回调, 供进度展示使用。
func tarGzDir(srcDir, dstFile string, onProgress func(done int64)) (int64, error) {
	out, err := os.Create(dstFile)
	if err != nil {
		return 0, err
	}
	defer func() { _ = out.Close() }()
	gz := gzip.NewWriter(out)
	tw := tar.NewWriter(gz)

	var done int64
	walkErr := filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == srcDir {
			return nil
		}
		rel, rerr := filepath.Rel(srcDir, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		// 软链接: 目录链接跳过; 文件链接按目标内容打包(与整目录上传语义一致)
		if d.Type()&os.ModeSymlink != 0 {
			ti, serr := os.Stat(p)
			if serr != nil || ti.IsDir() {
				return nil
			}
			return writeTarFile(tw, p, rel, ti, &done, onProgress)
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if d.IsDir() {
			hdr, herr := tar.FileInfoHeader(info, "")
			if herr != nil {
				return herr
			}
			hdr.Name = rel + "/"
			return tw.WriteHeader(hdr)
		}
		return writeTarFile(tw, p, rel, info, &done, onProgress)
	})
	if walkErr != nil {
		return done, walkErr
	}
	if err := tw.Close(); err != nil {
		return done, err
	}
	if err := gz.Close(); err != nil {
		return done, err
	}
	return done, out.Close()
}

// writeTarFile 写入一个普通文件条目, 按 info.Size() 限制读取长度,
// 避免打包过程中文件被追加导致条目大小与头部不符。
func writeTarFile(tw *tar.Writer, src, name string, info os.FileInfo, done *int64, onProgress func(int64)) error {
	hdr, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	hdr.Name = name
	hdr.Typeflag = tar.TypeReg
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	n, cerr := io.CopyN(tw, f, info.Size())
	*done += n
	if onProgress != nil {
		onProgress(*done)
	}
	if cerr != nil && cerr != io.EOF {
		return cerr
	}
	return nil
}

// untarGzTo 把 tar.gz 解包到 dstDir。条目名去掉 "./" 前缀;
// 越界路径(../ 或绝对路径)直接报错, 符号链接与设备文件跳过, 避免写到目标目录之外。
func untarGzTo(srcFile, dstDir string, onProgress func(done int64)) (int64, error) {
	in, err := os.Open(srcFile)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	root, err := filepath.Abs(dstDir)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return 0, err
	}

	var done int64
	for {
		hdr, terr := tr.Next()
		if terr == io.EOF {
			break
		}
		if terr != nil {
			return done, terr
		}
		name := strings.ReplaceAll(hdr.Name, "\\", "/")
		name = strings.TrimPrefix(name, "./")
		name = strings.TrimPrefix(name, "/")
		name = strings.TrimSuffix(name, "/")
		if name == "" || name == "." {
			continue
		}
		target := filepath.Join(root, filepath.FromSlash(name))
		if !withinDir(root, target) {
			return done, fmt.Errorf("压缩包条目越界: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return done, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return done, err
			}
			if err := writeExtracted(target, tr, hdr.Mode); err != nil {
				return done, err
			}
			done += hdr.Size
			if onProgress != nil {
				onProgress(done)
			}
		default:
			// 符号链接/硬链接/设备文件一律不落盘
		}
	}
	return done, nil
}

// withinDir 判断 target 是否位于 root 之内(已解析为绝对路径)。
func withinDir(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// writeExtracted 按条目权限写出单个文件。
func writeExtracted(target string, r io.Reader, mode int64) error {
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(mode)&0o777)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
