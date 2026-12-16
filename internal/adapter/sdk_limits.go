package adapter

import "time"

const (
	workerCPUSeconds = 30
	workerGoMemory   = 384 << 20
	workerRSSMemory  = 768 << 20
)

func monitorWorkerMemory(sample func() (bool, error), ticks <-chan time.Time, stop func()) {
	for range ticks {
		exceeded, err := sample()
		if err != nil || exceeded {
			stop()
			return
		}
	}
}
