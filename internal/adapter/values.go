package adapter

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const maxValues = 32

func validHostValues(values []string) bool {
	if len(values) > maxValues {
		return false
	}
	for _, name := range values {
		if !validHostPath(name) {
			return false
		}
	}
	return true
}

func hostValues(ctx context.Context, values []string) ([][]byte, error) {
	if !validHostValues(values) {
		return nil, errors.New("invalid values configuration")
	}
	var result [][]byte
	var total int64
	for _, name := range values {
		root, err := os.OpenRoot(filepath.Dir(name))
		if err != nil {
			return nil, errors.New("configured values file is missing or invalid")
		}
		file, err := openRootFile(root, filepath.Base(name))
		if err != nil {
			root.Close()
			return nil, errors.New("configured values file is missing or invalid")
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			file.Close()
			root.Close()
			return nil, errors.New("configured values file is missing or invalid")
		}
		content, err := io.ReadAll(io.LimitReader(contextReader{ctx, file}, maxBytes-total+1))
		file.Close()
		root.Close()
		if err != nil || int64(len(content)) > maxBytes-total {
			return nil, errors.New("configured values file exceeds limits or cannot be read")
		}
		total += int64(len(content))
		result = append(result, content)
	}
	return result, nil
}
