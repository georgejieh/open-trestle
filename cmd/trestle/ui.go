package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/georgejieh/open-trestle/internal/webui"
)

// `trestle ui` serves the local web UI for the repository in the current
// directory and opens it in the browser. It listens only on 127.0.0.1, and
// the address it opens carries a token that every API request must send.

func writeUIUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: trestle ui [--port N] [--no-open] [--stop-on-eof]")
	fmt.Fprintln(w, "  Opens the local web UI in your browser: the setup, reviews with live progress, and the findings with their code.")
	fmt.Fprintln(w, "  --port N    listen on 127.0.0.1:N instead of a free port")
	fmt.Fprintln(w, "  --no-open   print the address without opening the browser")
	fmt.Fprintln(w, "  --stop-on-eof  stop when standard input ends, for a program that runs it")
}

// uiInput is the standard input that --stop-on-eof reads. Tests replace it.
var uiInput io.Reader = os.Stdin

// uiOpenBrowser opens address in the default browser. It does not wait for
// the opener program, and reaps it when it exits. Tests replace it.
var uiOpenBrowser = func(address string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	case "darwin":
		command = exec.Command("open", address)
	default:
		command = exec.Command("xdg-open", address)
	}
	_, err := startReaped(command)
	return err
}

// startReaped starts command without waiting for it, and reaps it when it
// exits, so that no exited child is left behind. The channel receives the
// result of its wait.
func startReaped(command *exec.Cmd) (<-chan error, error) {
	if err := command.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	return exited, nil
}

func runUI(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("ui", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	port := flags.Int("port", 0, "")
	noOpen := flags.Bool("no-open", false, "")
	stopOnEOF := flags.Bool("stop-on-eof", false, "")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || *port < 0 || *port > 65535 {
		writeUIUsage(stderr)
		return 2
	}
	if *stopOnEOF {
		var stop context.CancelFunc
		ctx, stop = context.WithCancel(ctx)
		defer stop()
		go func() {
			defer stop()
			_, _ = io.Copy(io.Discard, uiInput)
		}()
	}
	checkout, _ := findRepositoryCheckout(ctx)
	server, address, err := webui.Listen(ctx, terminalBackend{checkout: checkout}, *port, webui.Files())
	if err != nil {
		return commandFail(stderr, 1, "ui", "the local web UI could not listen on 127.0.0.1 ("+err.Error()+").", "trestle ui --port N")
	}
	fmt.Fprintln(stdout, "Open Trestle is running at "+address)
	fmt.Fprintln(stdout, "The address includes a key for this session; do not share it. Press Ctrl-C to stop.")
	if !*noOpen {
		if err := uiOpenBrowser(address); err != nil {
			fmt.Fprintln(stderr, "The browser could not be opened ("+err.Error()+"). Open the address above yourself.")
		}
	}
	stopped := sayWhyStopping(ctx, stderr, uiStopNotice)
	err = server.Serve()
	stopped()
	if err != nil {
		return commandFail(stderr, 1, "ui", "the local web UI stopped: "+err.Error()+".")
	}
	return 0
}

// uiStopNotice is how long a stop takes before trestle ui says what it waits for.
const uiStopNotice = 2 * time.Second

// sayWhyStopping writes to w what the command waits for when it has not
// stopped within delay of the end of ctx. The function it returns ends that:
// nothing starts to be written after it, and it does not wait for a write to
// a reader that takes nothing.
func sayWhyStopping(ctx context.Context, w io.Writer, delay time.Duration) (stopped func()) {
	done := make(chan struct{})
	var once sync.Once
	go func() {
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		select {
		case <-done:
		case <-time.After(delay):
			once.Do(func() {
				go fmt.Fprintln(w, "Stopping: waiting for the work in progress to end, so that what a request cost is recorded. Press Ctrl-C again to stop at once.")
			})
		}
	}()
	return func() {
		once.Do(func() {})
		close(done)
	}
}
