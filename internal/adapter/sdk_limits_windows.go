//go:build windows

package adapter

import (
	"errors"
	"runtime/debug"
	"unsafe"

	"golang.org/x/sys/windows"
)

var workerJob windows.Handle

func installWorkerLimits() error {
	debug.SetMemoryLimit(workerGoMemory)
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return errors.New("worker limits unavailable")
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_JOB_TIME | windows.JOB_OBJECT_LIMIT_JOB_MEMORY |
		windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	limits.BasicLimitInformation.PerJobUserTimeLimit = int64(workerCPUSeconds) * 10_000_000
	limits.JobMemoryLimit = workerRSSMemory
	limits.ProcessMemoryLimit = workerRSSMemory
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return errors.New("worker limits unavailable")
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		_ = windows.CloseHandle(job)
		return errors.New("worker limits unavailable")
	}
	workerJob = job
	return nil
}
