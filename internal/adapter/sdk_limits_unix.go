//go:build darwin || linux

package adapter

import (
	"errors"
	"os"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"
)

func installWorkerLimits() error {
	if err := setWorkerCPU(syscall.Getrlimit, syscall.Setrlimit); err != nil {
		return err
	}
	debug.SetMemoryLimit(workerGoMemory)
	if exceeded, err := workerRSSExceeded(); err != nil || exceeded {
		return errors.New("worker memory limit unavailable or exceeded")
	}
	go monitorWorkerMemory(workerRSSExceeded, time.Tick(50*time.Millisecond), func() { os.Exit(1) })
	return nil
}

func setWorkerCPU(get, set func(int, *syscall.Rlimit) error) error {
	var limit syscall.Rlimit
	if err := get(syscall.RLIMIT_CPU, &limit); err != nil {
		return errors.New("worker limits unavailable")
	}
	if limit.Max > workerCPUSeconds {
		limit.Max = workerCPUSeconds
	}
	if limit.Cur > limit.Max {
		limit.Cur = limit.Max
	}
	if err := set(syscall.RLIMIT_CPU, &limit); err != nil {
		return errors.New("worker limits unavailable")
	}
	return nil
}

func workerRSSExceeded() (bool, error) {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		return false, err
	}
	rss := uint64(usage.Maxrss)
	if runtime.GOOS == "linux" {
		rss *= 1024
	}
	return rss > workerRSSMemory, nil
}
