package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	cliStdioHelperEnv = "HELM_DIFF_MCP_CLI_STDIO_HELPER"
	cliStdioConfigEnv = "HELM_DIFF_MCP_CLI_STDIO_CONFIG"
)

type cliKeepOpenReadCloser struct {
	io.ReadCloser
}

func (cliKeepOpenReadCloser) Close() error { return nil }

func TestCLIStdioLoadsConfigAndDiscoversTool(t *testing.T) {
	root := t.TempDir()
	baseline := filepath.Join(root, "baseline")
	candidate := filepath.Join(root, "candidate")
	for _, directory := range []string{baseline, candidate} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal("cannot create synthetic chart directory")
		}
	}
	config := filepath.Join(root, "config.yaml")
	data := []byte("timeout_seconds: 2\ntargets:\n  local_fixture:\n    baseline: " +
		strconv.Quote(baseline) + "\n    chart: " + strconv.Quote(candidate) + "\n")
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal("cannot write synthetic configuration")
	}

	processCtx, stopProcess := context.WithCancel(context.Background())
	defer stopProcess()
	cmd := exec.CommandContext(processCtx, os.Args[0], "-test.run=^TestCLIStdioProcessHelper$")
	cmd.Env = []string{
		cliStdioHelperEnv + "=1",
		cliStdioConfigEnv + "=" + config,
		"HOME=" + filepath.Join(root, "home"),
		"TMPDIR=" + root,
	}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "TEMP="+root, "TMP="+root)
		if systemRoot := os.Getenv("SystemRoot"); systemRoot != "" {
			cmd.Env = append(cmd.Env, "SystemRoot="+systemRoot)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "home"), 0700); err != nil {
		t.Fatal("cannot create isolated subprocess home")
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("cannot create subprocess input")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("cannot create subprocess output")
	}
	if err := cmd.Start(); err != nil {
		t.Fatal("cannot start CLI subprocess")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "cli-stdio-test"}, nil).Connect(ctx, &mcp.IOTransport{
		Reader: cliKeepOpenReadCloser{ReadCloser: stdout},
		Writer: stdin,
	}, nil)
	if err != nil {
		t.Fatal("CLI failed MCP initialization over stdio")
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "helm_diff" {
		t.Fatalf("unexpected CLI tool discovery: %v", err)
	}
	if err := session.Close(); err != nil {
		t.Fatal("cannot close MCP stdio session")
	}

	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("CLI subprocess exited with an error: %v", err)
		}
	case <-time.After(3 * time.Second):
		stopProcess()
		<-wait
		t.Fatal("CLI subprocess did not stop after client disconnect")
	}
}

func TestCLIStdioProcessHelper(t *testing.T) {
	if os.Getenv(cliStdioHelperEnv) != "1" {
		return
	}
	os.Args = []string{"helm-diff-mcp", "-config", os.Getenv(cliStdioConfigEnv)}
	main()
}
