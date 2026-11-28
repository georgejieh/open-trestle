package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/georgejieh/open-trestle/internal/tui"
)

// `trestle` with no arguments, in an interactive terminal, opens the
// terminal app (internal/tui): the repository's setup and review history, a
// review with live progress, the findings with their code, and the doctor
// checks. Anywhere else (standard input or output not a terminal, NO_COLOR
// set, or TERM=dumb) it prints the usage text and exits 2, exactly as
// before, so scripts see no change. The home reads local state: the setup
// folder, the usage folder and the credential store. Its only network
// request is the update notice's release list GET, at most once a day
// (update_notice.go).

// homeInteractive reports whether the home screen may be shown. Tests
// replace it.
var homeInteractive = func(stdin io.Reader, stdout io.Writer) bool {
	if _, noColor := os.LookupEnv("NO_COLOR"); noColor || os.Getenv("TERM") == "dumb" {
		return false
	}
	in, inFile := stdin.(*os.File)
	out, outFile := stdout.(*os.File)
	return inFile && outFile && isTerminal(in) && isTerminal(out)
}

// isTerminal reports a real terminal: one whose terminal settings can be
// read, which /dev/null and other character devices are not.
func isTerminal(file *os.File) bool {
	if info, err := file.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	_, ok := platformEchoTerminal(file)
	return ok
}

// homeDocs is where the guides are, in the repository and online.
const homeDocs = "https://github.com/georgejieh/open-trestle/tree/main/docs"

func runHome(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) int {
	if !homeInteractive(stdin, stdout) {
		writeUsage(stderr)
		return 2
	}
	checkout, _ := findRepositoryCheckout(ctx)
	if err := tui.Run(ctx, terminalBackend{checkout: checkout}, stdin, stdout); err != nil {
		fmt.Fprintln(stderr, "trestle: the terminal app stopped: "+err.Error())
		return 1
	}
	return 0
}

// homeReadChoice reads one line without reading past it, so a command the
// home screen starts next reads the following lines itself. Ctrl-C (a
// canceled context) or end of input reads as quit.
func homeReadChoice(ctx context.Context, stdin io.Reader) string {
	line := make(chan string, 1)
	go func() {
		var buffer []byte
		one := make([]byte, 1)
		for len(buffer) < initMaxAnswerBytes {
			n, err := stdin.Read(one)
			if n == 1 {
				if one[0] == '\n' {
					break
				}
				buffer = append(buffer, one[0])
			}
			if err != nil {
				if len(buffer) == 0 {
					line <- "q"
					return
				}
				break
			}
		}
		line <- strings.TrimSpace(string(buffer))
	}()
	select {
	case <-ctx.Done():
		return "q"
	case answer := <-line:
		return answer
	}
}
