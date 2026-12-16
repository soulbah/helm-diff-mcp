//go:build windows

package adapter

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWorkerLimitInstallationInChild(t *testing.T) {
	if os.Getenv("SDK_LIMITS_TEST") == "1" {
		if installWorkerLimits() != nil || workerJob == 0 {
			os.Exit(1)
		}
		var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if err := windows.QueryInformationJobObject(
			workerJob,
			int32(windows.JobObjectExtendedLimitInformation),
			uintptr(unsafe.Pointer(&limits)),
			uint32(unsafe.Sizeof(limits)),
			nil,
		); err != nil {
			os.Exit(2)
		}
		flags := uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
			windows.JOB_OBJECT_LIMIT_JOB_TIME |
			windows.JOB_OBJECT_LIMIT_JOB_MEMORY |
			windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY)
		if limits.BasicLimitInformation.LimitFlags&flags != flags ||
			limits.BasicLimitInformation.PerJobUserTimeLimit != int64(workerCPUSeconds)*10_000_000 ||
			limits.JobMemoryLimit != workerRSSMemory ||
			limits.ProcessMemoryLimit != workerRSSMemory ||
			debug.SetMemoryLimit(-1) != workerGoMemory {
			os.Exit(3)
		}
		time.Sleep(50 * time.Millisecond)
		os.Exit(0)
	}
	home := t.TempDir()
	_, code, err := runCommandInput(context.Background(), os.Args[0], []string{"-test.run=^TestWorkerLimitInstallationInChild$"},
		append(processEnvironment(home, filepath.Dir(os.Args[0])), "SDK_LIMITS_TEST=1"), nil)
	if err != nil || code != 0 {
		t.Fatalf("cannot install Windows worker limits in a child process: %d %v", code, err)
	}
}
