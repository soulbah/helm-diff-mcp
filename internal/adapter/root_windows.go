//go:build windows

package adapter

import (
	"errors"
	"os"
)

func openRootDir(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid chart directory")
	}
	dir, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	info, err = dir.Stat()
	if err != nil || !info.IsDir() {
		dir.Close()
		return nil, errors.New("invalid chart directory")
	}
	return dir, nil
}

func openRootFile(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() && !info.Mode().IsRegular() {
		return nil, errors.New("invalid chart file")
	}
	return root.OpenFile(name, os.O_RDONLY, 0)
}
