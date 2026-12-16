package adapter

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func validSandboxPath(name string) bool {
	return path.IsAbs(name) && path.Clean(name) == name && name != "/" && !strings.ContainsAny(name, "\\\x00\n\r") && strings.Count(name, "/") <= maxDepth
}

func validHostPath(name string) bool {
	if !filepath.IsAbs(name) || filepath.Clean(name) != name || strings.ContainsAny(name, "\x00\n\r") {
		return false
	}
	return name != filepath.VolumeName(name)+string(filepath.Separator)
}

func validSandboxValues(values []string) bool {
	if len(values) > maxValues {
		return false
	}
	for _, name := range values {
		if !validSandboxPath(name) {
			return false
		}
	}
	return true
}

func findSBX() string {
	for _, candidate := range []string{"/usr/local/bin/sbx", "/opt/homebrew/bin/sbx", "/usr/bin/sbx"} {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return candidate
		}
	}
	return ""
}

func decodeSandboxArchive(ctx context.Context, data []byte, root string, directory bool, count *int, total *int64) (sdkChart, error) {
	fail := func() (sdkChart, error) { return nil, errors.New("invalid sandbox source archive") }
	if len(data) < 1024 || len(data)%512 != 0 || !bytes.Equal(data[len(data)-1024:], make([]byte, 1024)) {
		return fail()
	}
	input := bytes.NewReader(data)
	reader := tar.NewReader(input)
	seen := map[string]bool{}
	directories := map[string]bool{}
	files := sdkChart{}
	rootSeen := false
	for {
		if ctx.Err() != nil {
			return nil, errors.New("sandbox source export cancelled")
		}
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fail()
		}
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag == tar.TypeDir {
			name = strings.TrimSuffix(name, "/")
		}
		if !fs.ValidPath(name) || strings.Contains(name, `\`) || seen[name] ||
			(name != root && !strings.HasPrefix(name, root+"/")) {
			return fail()
		}
		seen[name] = true
		(*count)++
		if *count > maxFiles || strings.Count(name, "/") > maxDepth {
			return fail()
		}
		if name == root {
			if rootSeen || (directory && h.Typeflag != tar.TypeDir) || (!directory && h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA) {
				return fail()
			}
			rootSeen = true
		} else if !rootSeen || !directory || !directories[path.Dir(name)] {
			return fail()
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if h.Size != 0 {
				return fail()
			}
			directories[name] = true
		case tar.TypeReg, tar.TypeRegA:
			if h.Size < 0 || h.Size > maxBytes-*total {
				return fail()
			}
			*total += h.Size
			content, err := io.ReadAll(io.LimitReader(contextReader{ctx, reader}, h.Size+1))
			if err != nil || int64(len(content)) != h.Size {
				return fail()
			}
			key := "."
			if directory {
				key = strings.TrimPrefix(name, root+"/")
			}
			files[key] = content
		default:
			return fail()
		}
	}
	rest, err := io.ReadAll(input)
	if err != nil || !rootSeen || len(bytes.Trim(rest, "\x00")) != 0 {
		return fail()
	}
	return files, nil
}

func (a *Adapter) readSandboxMemory(ctx context.Context, source *SandboxSource, chartPath string, valuesPaths []string) (sdkChart, [][]byte, error) {
	binary, home := source.Binary, source.Home
	if binary == "" {
		binary = a.sbxExecutable()
	}
	if binary == "" {
		return nil, nil, errors.New("docker sandbox CLI is unavailable")
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if !filepath.IsAbs(binary) || !filepath.IsAbs(home) || !targetName.MatchString(source.Name) ||
		!validSandboxPath(chartPath) || !validSandboxValues(valuesPaths) {
		return nil, nil, errors.New("invalid sandbox source configuration")
	}
	var bytesTotal int64
	filesTotal := 0
	export := func(name string, directory bool) (sdkChart, error) {
		if !validSandboxPath(name) {
			return nil, errors.New("invalid sandbox source configuration")
		}
		base := path.Base(name)
		args := []string{"--no-input", "exec", "--no-progress", source.Name, "/usr/bin/tar", "-C", path.Dir(name), "-cf", "-", "--", base}
		out, code, err := a.run(ctx, binary, args, []string{"HOME=" + home, "PATH=/usr/bin:/bin"})
		if err != nil || code != 0 || len(out) > 4<<20 {
			return nil, errors.New("sandbox source export failed")
		}
		return decodeSandboxArchive(ctx, out, base, directory, &filesTotal, &bytesTotal)
	}
	chart, err := export(chartPath, true)
	if err != nil {
		return nil, nil, err
	}
	var values [][]byte
	for _, name := range valuesPaths {
		file, err := export(name, false)
		if err != nil {
			return nil, nil, err
		}
		values = append(values, file["."])
	}
	return chart, values, nil
}
