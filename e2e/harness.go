//go:build e2e

// Package e2e drives the built voice-studio-mcp binary end-to-end over its
// stdio, opened with nlink-jp/mcp's client as a real MCP client opens it
// (organization ADR-030 §6).
//
// Run via `make test-e2e`, or manually:
//
//	VOICE_STUDIO_TEST_BINARY=$PWD/dist/voice-studio-mcp go test -tags e2e ./e2e/...
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nlink-jp/mcp"
	"github.com/nlink-jp/mcp/client"
)

// Harness owns one running server process.
type Harness struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.Reader
	cl     *client.Client
	// Home is the server's HOME when Start replaced it, empty otherwise.
	Home string
}

// requireBinary locates the binary under test, skipping the test when it has
// not been built.
func requireBinary(t *testing.T) (string, bool) {
	t.Helper()
	if p := os.Getenv("VOICE_STUDIO_TEST_BINARY"); p != "" {
		return p, true
	}
	p, err := filepath.Abs(filepath.Join("..", "dist", "voice-studio-mcp"))
	if err == nil {
		if _, statErr := os.Stat(p); statErr == nil {
			return p, true
		}
	}
	t.Skip("binary not built; run `make build` or set VOICE_STUDIO_TEST_BINARY")
	return "", false
}

// Start launches `binary serve --config configPath` with HOME set to a fresh
// temporary directory, so a run leaves nothing in the user's home: the master
// makes its private directory under the user cache directory, which is under
// $HOME.
func Start(t *testing.T, binary, configPath string) *Harness {
	t.Helper()
	return start(t, binary, configPath, t.TempDir())
}

// StartWithUserHome launches the server with the user's own HOME. The real
// engine needs it: managed mode starts AivisSpeech Engine with the server's
// environment, and the engine reads the installed voice models from under the
// home directory. A master run then leaves its (emptied) private directory in
// the user cache directory.
func StartWithUserHome(t *testing.T, binary, configPath string) *Harness {
	t.Helper()
	return start(t, binary, configPath, "")
}

// start launches the server; home replaces HOME (and XDG_CACHE_HOME, which
// Linux's user cache directory follows first) unless it is empty.
func start(t *testing.T, binary, configPath, home string) *Harness {
	t.Helper()
	args := []string{"serve"}
	if configPath != "" {
		args = append(args, "--config", configPath)
	}
	cmd := exec.Command(binary, args...)
	if home != "" {
		cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CACHE_HOME="+filepath.Join(home, ".cache"))
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", binary, err)
	}

	h := &Harness{t: t, cmd: cmd, stdin: stdin, stdout: stdout, Home: home}
	t.Cleanup(h.Close)
	return h
}

// Close ends the server (stdin EOF → clean shutdown) and reaps it.
func (h *Harness) Close() {
	if h.cl != nil {
		_ = h.cl.Close()
	}
	_ = h.stdin.Close()
	_ = h.cmd.Wait()
}

// Initialize opens the server with nlink-jp/mcp's client.
func (h *Harness) Initialize() error {
	return h.InitializeWithTimeout(10 * time.Second)
}

// InitializeWithTimeout opens the server, waiting up to timeout: with a real
// engine the server answers only once the engine is up.
func (h *Harness) InitializeWithTimeout(timeout time.Duration) error {
	conn, err := client.NewLineConn(h.stdout, h.stdin, func() { _ = h.cmd.Process.Kill() }, client.LineOptions{})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cl, err := client.Open(ctx, conn, client.Options{Client: mcp.Implementation{Name: "e2e", Version: "1"}})
	if err != nil {
		return err
	}
	h.cl = cl
	return nil
}

// ToolNames lists the tools the server registered.
func (h *Harness) ToolNames(timeout time.Duration) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	list, err := h.cl.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list.Tools))
	for _, tl := range list.Tools {
		names = append(names, tl.Name)
	}
	return names, nil
}

// CallTool calls one tool and returns the text of its first content block
// and isError. A protocol error is err.
func (h *Harness) CallTool(name string, arguments any, timeout time.Duration) (json.RawMessage, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	res, err := h.cl.CallTool(ctx, name, arguments, nil)
	if err != nil {
		return nil, false, err
	}
	if len(res.Content) == 0 {
		return nil, res.IsError, fmt.Errorf("tools/call returned no content")
	}
	var block struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(res.Content[0], &block); err != nil {
		return nil, res.IsError, fmt.Errorf("parse content block: %w", err)
	}
	return json.RawMessage(block.Text), res.IsError, nil
}
