package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// newPackageSource 建一棵发布暂存目录树，顶层目录名带平台和架构前缀。
func newPackageSource(t *testing.T) string {
	t.Helper()

	root := filepath.Join(t.TempDir(), "frp-test-linux-amd64")
	files := map[string]string{
		"frps":                 "frps-binary",
		"frpc":                 "frpc-binary",
		"data/config.json":     `{"server":"127.0.0.1"}`,
		"webui/index.html":     "<html>webui</html>",
		"webui/assets/app.js":  "console.log('ok');",
		"webui/assets/app.css": "body{color:red}",
	}
	for relative, content := range files {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("创建目录 %s: %v", relative, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("写入 %s: %v", relative, err)
		}
	}
	return root
}

func packageSourceDir(t *testing.T) string {
	t.Helper()

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位 package 测试源码目录")
	}
	return filepath.Dir(file)
}

// expectArchiveMode 断言归档条目的权限位；zip 与 tar 都只比较 Perm 位。
func expectArchiveMode(t *testing.T, name string, isDir bool, mode os.FileMode) {
	t.Helper()

	want := os.FileMode(regularMode)
	switch {
	case isDir:
		want = directoryMode
	case strings.HasSuffix(name, "/frps") || strings.HasSuffix(name, "/frpc") ||
		strings.HasSuffix(name, "/frps.exe") || strings.HasSuffix(name, "/frpc.exe"):
		want = binaryMode
	}
	if got := mode.Perm(); got != want {
		t.Fatalf("条目 %s 权限 = %04o，期望 %04o", name, got, want)
	}
}

func TestArchiveZipLayoutAndModes(t *testing.T) {
	source := newPackageSource(t)
	root := filepath.Base(source)
	output := filepath.Join(t.TempDir(), "nested", "frp.zip")

	if err := archive("zip", source, output); err != nil {
		t.Fatalf("生成 zip 归档失败: %v", err)
	}

	reader, err := zip.OpenReader(output)
	if err != nil {
		t.Fatalf("打开 zip 归档失败: %v", err)
	}
	defer reader.Close()

	seen := make(map[string]bool, len(reader.File))
	for _, file := range reader.File {
		if !strings.HasPrefix(file.Name, root+"/") {
			t.Fatalf("zip 条目 %q 缺少 %q 前缀", file.Name, root+"/")
		}
		seen[file.Name] = true
		expectArchiveMode(t, file.Name, file.FileInfo().IsDir(), file.Mode())
	}

	required := []string{
		root + "/frps",
		root + "/frpc",
		root + "/data/",
		root + "/data/config.json",
		root + "/webui/",
		root + "/webui/index.html",
		root + "/webui/assets/",
		root + "/webui/assets/app.js",
	}
	for _, name := range required {
		if !seen[name] {
			t.Fatalf("zip 归档缺少条目 %q", name)
		}
	}
}

func TestArchiveTarGzLayoutAndModes(t *testing.T) {
	source := newPackageSource(t)
	root := filepath.Base(source)
	output := filepath.Join(t.TempDir(), "frp.tar.gz")

	if err := archive("tar.gz", source, output); err != nil {
		t.Fatalf("生成 tar.gz 归档失败: %v", err)
	}

	file, err := os.Open(output)
	if err != nil {
		t.Fatalf("打开 tar.gz 归档失败: %v", err)
	}
	defer file.Close()

	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatalf("解压 gzip 失败: %v", err)
	}
	defer gzipReader.Close()

	tarReader := tar.NewReader(gzipReader)
	seen := make(map[string]bool)
	sawRoot := false
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取 tar 条目失败: %v", err)
		}

		if header.Name == root+"/" {
			sawRoot = true
			if header.Typeflag != tar.TypeDir {
				t.Fatalf("归档根 %q 类型 = %d，期望目录", header.Name, header.Typeflag)
			}
			if header.Mode != int64(directoryMode) {
				t.Fatalf("归档根 %q 权限 = %04o，期望 %04o", header.Name, header.Mode, directoryMode)
			}
			continue
		}

		if !strings.HasPrefix(header.Name, root+"/") {
			t.Fatalf("tar 条目 %q 缺少 %q 前缀", header.Name, root+"/")
		}
		seen[header.Name] = true
		isDir := header.Typeflag == tar.TypeDir
		expectArchiveMode(t, header.Name, isDir, os.FileMode(header.Mode))
	}
	if !sawRoot {
		t.Fatalf("tar 归档缺少根目录 %q", root+"/")
	}

	required := []string{
		root + "/frps",
		root + "/frpc",
		root + "/data/",
		root + "/data/config.json",
		root + "/webui/",
		root + "/webui/index.html",
		root + "/webui/assets/",
		root + "/webui/assets/app.js",
	}
	for _, name := range required {
		if !seen[name] {
			t.Fatalf("tar.gz 归档缺少条目 %q", name)
		}
	}
}

func TestCopyTreeRebuildsTarget(t *testing.T) {
	source := newPackageSource(t)
	target := filepath.Join(t.TempDir(), "staging")

	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("创建目标目录失败: %v", err)
	}
	stale := filepath.Join(target, "stale.txt")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatalf("写入旧文件失败: %v", err)
	}

	if err := copyTree(source, target); err != nil {
		t.Fatalf("复制目录树失败: %v", err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("copy 模式未清理目标目录旧文件: %v", err)
	}

	files := []string{
		"frps",
		"frpc",
		"data/config.json",
		"webui/index.html",
		"webui/assets/app.js",
		"webui/assets/app.css",
	}
	for _, relative := range files {
		path := filepath.Join(target, filepath.FromSlash(relative))
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("目标缺少文件 %s: %v", relative, err)
		}
		if info.IsDir() {
			t.Fatalf("目标条目 %s 应为文件", relative)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取目标文件 %s: %v", relative, err)
		}
		want, err := os.ReadFile(filepath.Join(source, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatalf("读取源文件 %s: %v", relative, err)
		}
		if string(content) != string(want) {
			t.Fatalf("目标文件 %s 内容不匹配", relative)
		}
	}
}

func TestArchiveRejectsUnsupportedFormat(t *testing.T) {
	source := newPackageSource(t)
	if err := archive("rar", source, filepath.Join(t.TempDir(), "frp.rar")); err == nil {
		t.Fatal("非法归档格式应返回错误")
	}
}

func TestUnsupportedModeExitsWithError(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "package-tool")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}

	build := exec.Command("go", "build", "-o", binary, "main.go")
	build.Dir = packageSourceDir(t)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建 package 工具失败: %v\n%s", err, output)
	}

	run := exec.Command(binary, "-mode", "bogus")
	output, err := run.CombinedOutput()
	if err == nil {
		t.Fatalf("非法 -mode 应以非零状态退出，输出: %s", output)
	}
	if !strings.Contains(string(output), "不支持的 -mode") {
		t.Fatalf("非法 -mode 错误信息不符合预期: %s", output)
	}
}
