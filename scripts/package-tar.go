package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	directoryMode = 0o755
	binaryMode    = 0o755
	regularMode   = 0o644
)

func main() {
	source := flag.String("source", "", "directory to archive")
	output := flag.String("output", "", "tar.gz output path")
	flag.Parse()

	if *source == "" || *output == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := createArchive(*source, *output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func createArchive(source, output string) (returnErr error) {
	source, err := filepath.Abs(source)
	if err != nil {
		return fmt.Errorf("resolve source directory: %w", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("stat source directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source is not a directory: %s", source)
	}

	output, err = filepath.Abs(output)
	if err != nil {
		return fmt.Errorf("resolve output path: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(output), ".package-*.tar.gz")
	if err != nil {
		return fmt.Errorf("create temporary archive: %w", err)
	}
	tempName := temp.Name()
	defer func() {
		_ = temp.Close()
		if returnErr != nil {
			_ = os.Remove(tempName)
		}
	}()

	gzipWriter := gzip.NewWriter(temp)
	tarWriter := tar.NewWriter(gzipWriter)
	if err := writeTree(tarWriter, source); err != nil {
		_ = tarWriter.Close()
		_ = gzipWriter.Close()
		return err
	}
	if err := tarWriter.Close(); err != nil {
		_ = gzipWriter.Close()
		return fmt.Errorf("close tar archive: %w", err)
	}
	if err := gzipWriter.Close(); err != nil {
		return fmt.Errorf("close gzip archive: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary archive: %w", err)
	}
	if err := os.Remove(output); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove existing archive: %w", err)
	}
	if err := os.Rename(tempName, output); err != nil {
		return fmt.Errorf("publish archive: %w", err)
	}
	return nil
}

func writeTree(writer *tar.Writer, source string) error {
	rootName := filepath.Base(source)
	return filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat archive entry %s: %w", path, err)
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported archive entry %s: %s", path, info.Mode().Type())
		}

		relative, err := filepath.Rel(source, path)
		if err != nil {
			return fmt.Errorf("resolve archive entry %s: %w", path, err)
		}
		name := rootName
		if relative != "." {
			name += "/" + filepath.ToSlash(relative)
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return fmt.Errorf("create archive header %s: %w", name, err)
		}
		header.Name = name
		header.Mode = archiveMode(relative, info.IsDir())
		if info.IsDir() && !strings.HasSuffix(header.Name, "/") {
			header.Name += "/"
		}
		if err := writer.WriteHeader(header); err != nil {
			return fmt.Errorf("write archive header %s: %w", name, err)
		}
		if info.IsDir() {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("open archive entry %s: %w", path, err)
		}
		_, copyErr := io.Copy(writer, file)
		closeErr := file.Close()
		if copyErr != nil {
			return fmt.Errorf("write archive entry %s: %w", path, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close archive entry %s: %w", path, closeErr)
		}
		return nil
	})
}

func archiveMode(relative string, directory bool) int64 {
	if directory {
		return directoryMode
	}
	name := filepath.ToSlash(relative)
	if name == "frpc" || name == "frps" {
		return binaryMode
	}
	return regularMode
}
