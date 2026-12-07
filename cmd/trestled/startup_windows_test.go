//go:build windows

package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/georgejieh/open-trestle/internal/ownersonly/ownersonlytest"
)

// listeningWriter closes listening on the first write, which run makes once
// its listener is open.
type listeningWriter struct {
	once      sync.Once
	listening chan struct{}
}

func (w *listeningWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.listening) })
	return len(p), nil
}

func windowsDaemonArgs(root string) []string {
	return []string{"--listen", "127.0.0.1:0", "--state-dir", root, "--tenant", "tenant-a", "--repository", "repo-a"}
}

func windowsDaemonEnvironment() func(string) string {
	return daemonEnvironment(map[string]string{"OPEN_TRESTLE_API_TOKEN": "01234567890123456789012345678901"})
}

// TestDaemonOnWindowsStartsRunsAndRestarts builds the daemon with its default
// configuration in a new state folder, serves until the context ends, and
// starts it again on the state it left.
func TestDaemonOnWindowsStartsRunsAndRestarts(t *testing.T) {
	root := filepath.Join(ownersonlytest.TempDir(t), "state")
	daemon, err := buildDaemon(context.Background(), windowsDaemonArgs(root), windowsDaemonEnvironment(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{root, filepath.Join(root, "artifacts"), filepath.Join(root, "audit"), filepath.Join(root, "diagnostics")} {
		ownersonlytest.RequireOwnerOnly(t, path)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/tenant-a/repositories/repo-a/runtime", nil)
	request.Header.Set("Authorization", "Bearer 01234567890123456789012345678901")
	status := httptest.NewRecorder()
	daemon.server.Handler.ServeHTTP(status, request)
	if status.Code != http.StatusOK {
		t.Fatalf("runtime=%d %s", status.Code, status.Body.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writer := &listeningWriter{listening: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- daemon.run(ctx, writer) }()
	select {
	case <-writer.listening:
	case err := <-done:
		t.Fatalf("run returned before listening: %v", err)
	case <-time.After(time.Minute):
		t.Fatal("run did not open a listener")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	restarted, err := buildDaemon(context.Background(), windowsDaemonArgs(root), windowsDaemonEnvironment(), io.Discard)
	if err != nil {
		t.Fatalf("restart on existing state: %v", err)
	}
	if err := restarted.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDaemonOnWindowsRefusesStateOthersCanRead(t *testing.T) {
	root := filepath.Join(ownersonlytest.TempDir(t), "state")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	ownersonlytest.Grant(t, root, ownersonlytest.Users+":(RX)")
	daemon, err := buildDaemon(context.Background(), windowsDaemonArgs(root), windowsDaemonEnvironment(), io.Discard)
	if err == nil || daemon != nil {
		if daemon != nil {
			_ = daemon.Close()
		}
		t.Fatalf("state others can read accepted: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "artifacts")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused state was written: %v", err)
	}
}
