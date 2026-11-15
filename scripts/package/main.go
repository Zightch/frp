// Command package 负责发布产物的暂存与归档。
//
// 它让同一份 Makefile 在 cmd.exe、PowerShell 和 POSIX shell 下都能跑，
// 不依赖 zip / tar / xcopy / Compress-Archive 这些平台各自的工具。
//
// 归档保持现有布局：顶层目录为 frp-<平台>-<架构>；Linux 归档里只有 frps、frpc
// 两个二进制是 0755，其余文件 0644，目录 0755。
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

const (
	modeArchive = "archive"
	modeCopy    = "copy"

	directoryMode = 0o755
	binaryMode    = 0o755
	regularMode   = 0o644
)

func main() {
	mode := flag.String("mode", modeArchive, "archive: zip/tar.gz 归档；copy: 复制目录树")
	format := flag.String("format", "", "归档格式：zip 或 tar.gz")
	src := flag.String("src", "", "源目录")
	out := flag.String("out", "", "归档输出路径")
	dst := flag.String("dst", "", "copy 模式的目标目录")
	flag.Parse()

	switch *mode {
	case modeArchive:
		if *src == "" || *out == "" {
			fail("archive 模式需要 -src 和 -out")
		}
		if err := archive(*format, *src, *out); err != nil {
			fail("%v", err)
		}
	case modeCopy:
		if *src == "" || *dst == "" {
			fail("copy 模式需要 -src 和 -dst")
		}
		if err := copyTree(*src, *dst); err != nil {
			fail("%v", err)
		}
	default:
		fail("不支持的 -mode %q", *mode)
	}
}

func archive(format, src, out string) error {
	if format != "zip" && format != "tar.gz" {
		return fmt.Errorf("不支持的归档格式 %q", format)
	}
	entries, root, err := collect(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), directoryMode); err != nil {
		return fmt.Errorf("创建输出目录: %w", err)
	}

	temp, err := os.CreateTemp(filepath.Dir(out), ".package-*")
	if err != nil {
		return fmt.Errorf("创建临时归档: %w", err)
	}
	tempName := temp.Name()
	defer func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}()

	if format == "zip" {
		err = writeZip(temp, root, entries)
	} else {
		err = writeTarGz(temp, root, entries)
	}
	if err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("关闭临时归档: %w", err)
	}

	if err := os.Remove(out); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("删除旧归档: %w", err)
	}
	if err := os.Rename(tempName, out); err != nil {
		return fmt.Errorf("发布归档: %w", err)
	}
	return nil
}

type entry struct {
	relative string
	path     string
	info     fs.FileInfo
}

// collect 按名字排序收集源目录下的所有条目。
func collect(src string) ([]entry, string, error) {
	root, err := filepath.Abs(src)
	if err != nil {
		return nil, "", fmt.Errorf("解析源目录: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, "", fmt.Errorf("读取源目录: %w", err)
	}
	if !info.IsDir() {
		return nil, "", fmt.Errorf("源路径不是目录: %s", root)
	}

	var entries []entry
	err = filepath.Walk(root, func(path string, info fs.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("不支持的条目 %s: %s", path, info.Mode().Type())
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		entries = append(entries, entry{
			relative: filepath.ToSlash(relative),
			path:     path,
			info:     info,
		})
		return nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("遍历源目录: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].relative < entries[j].relative })
	return entries, filepath.Base(root), nil
}

func writeZip(out io.Writer, root string, entries []entry) error {
	writer := zip.NewWriter(out)
	for _, item := range entries {
		name := root + "/" + item.relative
		if item.info.IsDir() {
			name += "/"
		}
		header := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: item.info.ModTime(),
		}
		header.SetMode(fileMode(item))
		part, err := writer.CreateHeader(header)
		if err != nil {
			return fmt.Errorf("创建 zip 条目 %s: %w", name, err)
		}
		if item.info.IsDir() {
			continue
		}
		if err := copyFile(part, item.path); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("结束 zip: %w", err)
	}
	return nil
}

func writeTarGz(out io.Writer, root string, entries []entry) error {
	gzipWriter := gzip.NewWriter(out)
	tarWriter := tar.NewWriter(gzipWriter)

	rootHeader := &tar.Header{
		Name:     root + "/",
		Mode:     directoryMode,
		Typeflag: tar.TypeDir,
	}
	if err := tarWriter.WriteHeader(rootHeader); err != nil {
		return fmt.Errorf("写入归档根目录: %w", err)
	}

	for _, item := range entries {
		name := root + "/" + item.relative
		header := &tar.Header{
			Name:    name,
			Mode:    int64(fileMode(item)),
			ModTime: item.info.ModTime(),
		}
		if item.info.IsDir() {
			header.Typeflag = tar.TypeDir
			header.Name = name + "/"
		} else {
			header.Typeflag = tar.TypeReg
			header.Size = item.info.Size()
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			return fmt.Errorf("写入归档头 %s: %w", name, err)
		}
		if item.info.IsDir() {
			continue
		}
		if err := copyFile(tarWriter, item.path); err != nil {
			return err
		}
	}
	if err := tarWriter.Close(); err != nil {
		return fmt.Errorf("结束 tar: %w", err)
	}
	if err := gzipWriter.Close(); err != nil {
		return fmt.Errorf("结束 gzip: %w", err)
	}
	return nil
}

// fileMode 只把两个顶层二进制标成可执行，其余保持普通文件权限。
func fileMode(item entry) fs.FileMode {
	if item.info.IsDir() {
		return directoryMode
	}
	switch item.relative {
	case "frps", "frpc", "frps.exe", "frpc.exe":
		return binaryMode
	}
	return regularMode
}

func copyTree(src, dst string) error {
	root, err := filepath.Abs(src)
	if err != nil {
		return fmt.Errorf("解析源目录: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("读取源目录: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("源路径不是目录: %s", root)
	}
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("清理目标目录: %w", err)
	}
	return filepath.Walk(root, func(path string, info fs.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, relative)
		if info.IsDir() {
			return os.MkdirAll(target, directoryMode)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("不支持的条目 %s: %s", path, info.Mode().Type())
		}
		if err := os.MkdirAll(filepath.Dir(target), directoryMode); err != nil {
			return err
		}
		if err := copyFileTo(target, path); err != nil {
			return err
		}
		return os.Chmod(target, 0o644)
	})
}

func copyFile(destination io.Writer, source string) error {
	file, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("打开 %s: %w", source, err)
	}
	defer file.Close()
	if _, err := io.Copy(destination, file); err != nil {
		return fmt.Errorf("写入 %s: %w", source, err)
	}
	return nil
}

func copyFileTo(destination, source string) error {
	file, err := os.Create(destination)
	if err != nil {
		return fmt.Errorf("创建 %s: %w", destination, err)
	}
	if err := copyFile(file, source); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("关闭 %s: %w", destination, err)
	}
	return nil
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "package: "+format+"\n", args...)
	os.Exit(1)
}
