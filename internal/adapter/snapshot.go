package adapter

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const (
	maxFiles = 10000
	maxBytes = 64 << 20
	maxDepth = 128
)

// snapshotMemory reads a chart without following links outside the configured root.
func snapshotMemory(ctx context.Context, source string) (sdkChart, error) {
	root, err := os.OpenRoot(source)
	if err != nil {
		return nil, errors.New("cannot open chart")
	}
	defer root.Close()
	files := 0
	var size int64
	result := make(sdkChart)
	var walk func(string, int) error
	walk = func(name string, depth int) error {
		if ctx.Err() != nil {
			return errors.New("chart snapshot cancelled")
		}
		if depth > maxDepth {
			return errors.New("chart exceeds snapshot limits")
		}
		dir, err := openRootDir(root, name)
		if err != nil {
			return errors.New("cannot read chart directory")
		}
		defer dir.Close()
		for {
			entries, readErr := dir.ReadDir(128)
			for _, entry := range entries {
				if ctx.Err() != nil {
					return errors.New("chart snapshot cancelled")
				}
				files++
				if files > maxFiles {
					return errors.New("chart exceeds snapshot limits")
				}
				if entry.Type()&os.ModeSymlink != 0 {
					return errors.New("chart contains a symbolic link")
				}
				child := filepath.Join(name, entry.Name())
				f, err := openRootFile(root, child)
				if err != nil {
					return errors.New("cannot read chart file")
				}
				info, err := f.Stat()
				if err != nil {
					f.Close()
					return errors.New("cannot read chart file")
				}
				if info.IsDir() {
					f.Close()
					if err := walk(child, depth+1); err != nil {
						return err
					}
					continue
				}
				if !info.Mode().IsRegular() {
					f.Close()
					return errors.New("chart contains a non-regular file")
				}
				content, fileErr := io.ReadAll(io.LimitReader(contextReader{ctx, f}, maxBytes-size+1))
				f.Close()
				size += int64(len(content))
				if fileErr != nil || size > maxBytes {
					return errors.New("chart exceeds snapshot limits or cannot be read")
				}
				result[filepath.ToSlash(child)] = content
			}
			if readErr == io.EOF {
				return nil
			}
			if readErr != nil {
				return errors.New("cannot read chart directory")
			}
		}
	}
	if err := walk(".", 0); err != nil {
		return nil, err
	}
	return result, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
