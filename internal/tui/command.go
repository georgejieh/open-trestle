package tui

import (
	"fmt"
	"io"
	"os/exec"

	tea "charm.land/bubbletea/v2"
)

// pausedCommand runs another trestle command in the terminal and then waits
// for Enter, so that its last lines stay readable before the app returns.
type pausedCommand struct {
	command *exec.Cmd
	in      io.Reader
	out     io.Writer
}

func (p *pausedCommand) SetStdin(in io.Reader)   { p.in, p.command.Stdin = in, in }
func (p *pausedCommand) SetStdout(out io.Writer) { p.out, p.command.Stdout = out, out }
func (p *pausedCommand) SetStderr(out io.Writer) { p.command.Stderr = out }

func (p *pausedCommand) Run() error {
	err := p.command.Run()
	if p.out != nil {
		fmt.Fprint(p.out, "\nPress Enter to return to Open Trestle.")
	}
	if p.in != nil {
		one := make([]byte, 1)
		for {
			if n, readErr := p.in.Read(one); readErr != nil || n == 1 && one[0] == '\n' {
				break
			}
		}
	}
	return err
}

// runCommand runs `trestle args...` in the terminal and reloads the home.
func (a *app) runCommand(args ...string) tea.Cmd {
	return tea.Exec(&pausedCommand{command: a.backend.Command(args...)}, func(err error) tea.Msg { return execMsg{err} })
}
