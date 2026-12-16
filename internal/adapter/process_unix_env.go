//go:build darwin || linux

package adapter

func processEnvironment(home, path string) []string {
	return []string{"HOME=" + home, "PATH=" + path, "TMPDIR=" + home}
}
