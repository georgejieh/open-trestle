package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// `trestle ui` prints the address with its token, opens it, and serves the
// page and the API on 127.0.0.1 until it is stopped.
func TestUIServesThePageAndTheAPIOnLoopback(t *testing.T) {
	checkout := latestChangeCheckout(t)
	latestChangeSetup(t, checkout)
	t.Chdir(checkout)
	opened := make(chan string, 1)
	previous := uiOpenBrowser
	uiOpenBrowser = func(address string) error { opened <- address; return nil }
	t.Cleanup(func() { uiOpenBrowser = previous })
	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- runUI(ctx, nil, &stdout, &stderr) }()
	var address string
	select {
	case address = <-opened:
	case <-time.After(30 * time.Second):
		t.Fatalf("the browser was not opened: %s %s", stdout.String(), stderr.String())
	}
	base, token, found := strings.Cut(address, "/#token=")
	if !found || !strings.HasPrefix(base, "http://127.0.0.1:") || len(token) != 64 {
		t.Fatalf("address %q", address)
	}
	page, err := http.Get(base + "/")
	if err != nil || page.StatusCode != http.StatusOK {
		t.Fatalf("page: %v %v", page, err)
	}
	page.Body.Close()
	request, _ := http.NewRequest(http.MethodGet, base+"/api/home", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	home, err := http.DefaultClient.Do(request)
	if err != nil || home.StatusCode != http.StatusOK {
		t.Fatalf("home: %v %v", home, err)
	}
	body, _ := io.ReadAll(home.Body)
	home.Body.Close()
	if !strings.Contains(string(body), `"ready":true`) {
		t.Fatalf("home %s", body)
	}
	cancel()
	if code := <-done; code != 0 || !strings.Contains(stdout.String(), "Open Trestle is running at "+address) {
		t.Fatalf("exit=%d\n%s\n%s", code, stdout.String(), stderr.String())
	}
}

func TestUIRefusesBadFlags(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runUI(context.Background(), []string{"--port", "70000"}, &stdout, &stderr); code != 2 || !strings.HasPrefix(stderr.String(), "usage: trestle ui") {
		t.Fatalf("exit=%d %s", code, stderr.String())
	}
}

// With --stop-on-eof a program that runs `trestle ui` stops it by closing its
// standard input.
func TestUIStopsWhenItsInputEnds(t *testing.T) {
	checkout := latestChangeCheckout(t)
	t.Chdir(checkout)
	input, writer := io.Pipe()
	previous := uiInput
	uiInput = input
	t.Cleanup(func() { uiInput = previous })
	started := make(chan struct{})
	stdout := writerFunc(func(p []byte) (int, error) {
		if bytes.HasPrefix(p, []byte("Open Trestle is running at ")) {
			close(started)
		}
		return len(p), nil
	})
	done := make(chan int, 1)
	go func() {
		done <- runUI(context.Background(), []string{"--no-open", "--stop-on-eof"}, stdout, io.Discard)
	}()
	<-started
	select {
	case code := <-done:
		t.Fatalf("stopped with its input open: %d", code)
	case <-time.After(200 * time.Millisecond):
	}
	writer.Close()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit=%d", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("still running after its input ended")
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestUISaysWhyItIsStillStopping(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out bytes.Buffer
	stopped := sayWhyStopping(ctx, &out, time.Hour)
	cancel()
	stopped()
	if out.Len() != 0 {
		t.Fatalf("a quick stop said %q", out.String())
	}
	read, write := io.Pipe()
	stopped = sayWhyStopping(ctx, write, 0)
	line, err := bufio.NewReader(read).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "Stopping: ") {
		t.Fatalf("a slow stop said %q, %v", line, err)
	}
	stopped()
}

// stuckWriter never returns from a write until it is released.
type stuckWriter struct{ entered, release chan struct{} }

func (w stuckWriter) Write(b []byte) (int, error) {
	close(w.entered)
	<-w.release
	return len(b), nil
}

func TestUIStopsWhileItsNoticeIsNotRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := stuckWriter{make(chan struct{}), make(chan struct{})}
	defer close(w.release)
	stopped := sayWhyStopping(ctx, w, 0)
	<-w.entered
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		stopped()
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("a notice that nobody reads holds the exit")
	}
}
