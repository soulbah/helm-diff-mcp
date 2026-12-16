package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

func (a *Adapter) executeSDKWorker(ctx context.Context, mode string, request sdkWorkerRequest, tmp string) ([]byte, error) {
	input, err := json.Marshal(request)
	if err != nil || len(input) > 192<<20 {
		return nil, errors.New("worker input exceeds limits")
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, errors.New("cannot start internal worker")
	}
	path := "/usr/bin:/bin"
	if runtime.GOOS == "windows" {
		path = filepath.Dir(executable)
	}
	out, code, err := a.workerCommand(ctx, executable, []string{"--internal-" + mode},
		processEnvironment(tmp, path), input)
	if err != nil || code != 0 {
		return nil, errors.New("internal worker failed")
	}
	return out, nil
}
