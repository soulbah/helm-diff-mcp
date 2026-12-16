//go:build windows

package adapter

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsProcessCancellationKillsChild(t *testing.T) {
	const helperEnv = "SDK_PROCESS_CANCELLATION_TEST"
	if os.Getenv(helperEnv) == "1" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal("cannot resolve process test executable")
	}
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, _, err = runCommandInput(ctx, executable, []string{"-test.run=^TestWindowsProcessCancellationKillsChild$"},
		append(processEnvironment(home, filepath.Dir(executable)), helperEnv+"=1"), nil)
	if err == nil || err.Error() != "process cancelled" {
		t.Fatalf("Windows process cancellation was not enforced: %v", err)
	}
}
