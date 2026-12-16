//go:build darwin || linux

package adapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestWorkerCPULimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		initial syscall.Rlimit
		want    syscall.Rlimit
		err     error
	}{
		{"caps CPU", syscall.Rlimit{Cur: 100, Max: 100}, syscall.Rlimit{Cur: workerCPUSeconds, Max: workerCPUSeconds}, nil},
		{"preserves lower limit", syscall.Rlimit{Cur: 5, Max: 10}, syscall.Rlimit{Cur: 5, Max: 10}, nil},
		{"fails closed", syscall.Rlimit{Cur: 100, Max: 100}, syscall.Rlimit{Cur: workerCPUSeconds, Max: workerCPUSeconds}, errors.New("PRIVATE")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := setWorkerCPU(func(resource int, limit *syscall.Rlimit) error {
				if resource != syscall.RLIMIT_CPU {
					t.Fatal("wrong resource")
				}
				*limit = tc.initial
				return nil
			}, func(resource int, limit *syscall.Rlimit) error {
				if resource != syscall.RLIMIT_CPU || *limit != tc.want {
					t.Fatal("incorrect CPU limit")
				}
				return tc.err
			})
			if (err != nil) != (tc.err != nil) || err != nil && strings.Contains(err.Error(), "PRIVATE") {
				t.Fatalf("unexpected limit result: %v", err)
			}
		})
	}
}

func TestWorkerLimitInstallationInChild(t *testing.T) {
	if os.Getenv("SDK_LIMITS_TEST") == "1" {
		if installWorkerLimits() != nil {
			os.Exit(1)
		}
		var limit syscall.Rlimit
		if syscall.Getrlimit(syscall.RLIMIT_CPU, &limit) != nil || limit.Max > workerCPUSeconds || limit.Cur > limit.Max {
			os.Exit(2)
		}
		os.Exit(0)
	}
	home := t.TempDir()
	_, code, err := runCommandInput(context.Background(), os.Args[0], []string{"-test.run=^TestWorkerLimitInstallationInChild$"},
		append(processEnvironment(home, filepath.Dir(os.Args[0])), "SDK_LIMITS_TEST=1"), nil)
	if err != nil || code != 0 {
		t.Fatalf("cannot install CPU limit in test process: %d %v", code, err)
	}
}
