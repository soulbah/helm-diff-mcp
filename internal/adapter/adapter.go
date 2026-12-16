package adapter

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
)

type runner func(context.Context, string, []string, []string) ([]byte, int, error)

type Adapter struct {
	config        Config
	run           runner
	slot          chan struct{}
	sbxExecutable func() string
	worker        func(context.Context, string, sdkWorkerRequest, string) ([]byte, error)
	workerCommand func(context.Context, string, []string, []string, []byte) ([]byte, int, error)
}

func New(c Config) *Adapter {
	a := &Adapter{config: c, run: runCommand, slot: make(chan struct{}, 1), sbxExecutable: findSBX}
	a.worker = a.executeSDKWorker
	a.workerCommand = runWorkerCommand
	return a
}

func (a *Adapter) Compare(ctx context.Context, name string) (Summary, error) {
	return a.compare(ctx, name, "", "")
}

type limitedBuffer struct {
	bytes.Buffer
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > (4<<20)-b.Len() {
		b.overflow = true
		return 0, errors.New("output limit exceeded")
	}
	return b.Buffer.Write(p)
}

func runCommand(ctx context.Context, executable string, args, env []string) ([]byte, int, error) {
	return runCommandInput(ctx, executable, args, env, nil)
}

func runCommandInput(ctx context.Context, executable string, args, env []string, input []byte) ([]byte, int, error) {
	return runProcess(ctx, executable, args, env, input, false)
}

func runWorkerCommand(ctx context.Context, executable string, args, env []string, input []byte) ([]byte, int, error) {
	return runProcess(ctx, executable, args, env, input, true)
}

type observedOutput struct{ written bool }

func (o *observedOutput) Write(p []byte) (int, error) {
	o.written = o.written || len(p) > 0
	return len(p), nil
}

func runProcess(ctx context.Context, executable string, args, env []string, input []byte, rejectStderr bool) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Env = env
	cmd.Dir = envValue(env, "HOME")
	cmd.Stdin = bytes.NewReader(input)
	var stdout limitedBuffer
	cmd.Stdout = &stdout
	var stderr observedOutput
	if rejectStderr {
		cmd.Stderr = &stderr
	} else {
		cmd.Stderr = io.Discard
	}
	cleanup, err := startProcess(cmd, rejectStderr)
	if err != nil {
		return nil, 0, errors.New("process failed")
	}
	err = cmd.Wait()
	cleanup()
	if stdout.overflow {
		return nil, 0, errors.New("output limit exceeded")
	}
	if stderr.written {
		return nil, 0, errors.New("worker reported an error")
	}
	if ctx.Err() != nil {
		return nil, 0, errors.New("process cancelled")
	}
	if err == nil {
		return stdout.Bytes(), 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return stdout.Bytes(), exit.ExitCode(), nil
	}
	return nil, 0, errors.New("process failed")
}

func envValue(env []string, key string) string {
	for _, s := range env {
		if len(s) > len(key) && s[:len(key)+1] == key+"=" {
			return s[len(key)+1:]
		}
	}
	return ""
}
