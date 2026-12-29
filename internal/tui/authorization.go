package tui

import (
	"context"
	"io"
	"os/exec"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"

	"github.com/nelvko/lazyclash/internal/app"
	"github.com/nelvko/lazyclash/internal/tui/internal/terminal"
)

type terminalHandoffKey struct{}

// TrackTerminalHandoff lets the signal handler distinguish Ctrl+C at a
// foreground authorization prompt from an interrupt of the application. The terminal
// sends SIGINT to both processes in the foreground process group.
func TrackTerminalHandoff(ctx context.Context) (context.Context, func() bool) {
	active := new(atomic.Bool)
	return context.WithValue(ctx, terminalHandoffKey{}, active), active.Load
}

func (m *Model) execAuthorization(cmd *exec.Cmd, done tea.ExecCallback) tea.Cmd {
	handoff, _ := m.opCtx.Value(terminalHandoffKey{}).(*atomic.Bool)
	if handoff != nil {
		handoff.Store(true)
	}
	return terminal.ExecProcess(cmd, func(err error) tea.Msg {
		if handoff != nil {
			handoff.Store(false)
		}
		return done(err)
	})
}

// The foreground command handles its own /dev/tty. In particular stdin
// remains available for the one-shot installer's staging stream.
type permissionCommand struct {
	run     func() error
	handoff *atomic.Bool
}

func (*permissionCommand) SetStdin(io.Reader)  {}
func (*permissionCommand) SetStdout(io.Writer) {}
func (*permissionCommand) SetStderr(io.Writer) {}
func (c *permissionCommand) Run() error {
	if c.handoff != nil {
		c.handoff.Store(true)
		defer c.handoff.Store(false)
	}
	return c.run()
}

// A single permission transaction may request one foreground handoff.
// Downloads, validation, service restarts and post-action reads still run
// in the normal job with progress, cancellation and terminal restoration.
func withPermissionTerminal(ctx context.Context, work func(context.Context) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		requests := make(chan func() error)
		response := make(chan error, 1)
		result := make(chan tea.Msg, 1)
		job := app.WithPermissionPrompt(ctx, func(run func() error) error {
			select {
			case requests <- run:
				return <-response
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		go func() { result <- work(job) }()
		select {
		case msg := <-result:
			return msg
		case run := <-requests:
			handoff, _ := ctx.Value(terminalHandoffKey{}).(*atomic.Bool)
			cmd := &permissionCommand{run: run, handoff: handoff}
			return tea.Exec(cmd, func(err error) tea.Msg {
				response <- err
				return <-result
			})()
		}
	}
}
