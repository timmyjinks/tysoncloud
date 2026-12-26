package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/gorilla/mux"
	"github.com/gorilla/websocket"
	"github.com/timmyjinks/tysoncloud/deploy"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	utilexec "k8s.io/client-go/util/exec"
)

const (
	maxShells         = 10
	maxShellTime      = 12 * time.Hour
	shellStartTimeout = 10 * time.Second

	shellStdout = 1
	shellStderr = 2
)

// defaultShell prefers bash. The terminal type is $1 so it's never parsed as
// shell code.
const defaultShell = `export TERM="$1"; if command -v bash >/dev/null 2>&1; then exec bash; fi; exec sh`

// shellStart is the client's first message, as text. After it, binary messages
// are stdin and text messages are shellInput. The server answers with binary
// messages, whose first byte says stdout or stderr, and ends with a shellEnd.
type shellStart struct {
	Command []string `json:"command"` // empty for an interactive shell
	TTY     bool     `json:"tty"`
	Term    string   `json:"term"`
	Cols    uint16   `json:"cols"`
	Rows    uint16   `json:"rows"`
}

type shellInput struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
	EOF  bool   `json:"eof"`
}

type shellEnd struct {
	Exit  *int   `json:"exit,omitempty"`
	Error string `json:"error,omitempty"`
}

func (s shellStart) command() []string {
	if len(s.Command) > 0 {
		return s.Command
	}
	term := s.Term
	if term == "" {
		term = "xterm-256color"
	}
	return []string{"sh", "-c", defaultShell, "sh", term}
}

func (app *Application) ServiceShell(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	service, err := app.Store.GetService(mux.Vars(r)["service_id"], claims.Subject)
	if err != nil || service.ProjectId != mux.Vars(r)["project_id"] {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}
	app.openShell(w, r, claims.Subject, service.Id, deploy.Service{Namespace: "proj-" + service.ProjectId, Name: service.ResourceName})
}

func (app *Application) GithubServiceShell(w http.ResponseWriter, r *http.Request) {
	claims, ok := clerk.SessionClaimsFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized, nil)
		return
	}
	service, err := app.Store.GetGithubService(mux.Vars(r)["github_service_id"], claims.Subject)
	if err != nil || service.ProjectId != mux.Vars(r)["project_id"] {
		writeError(w, http.StatusNotFound, "We couldn't find that service.", err)
		return
	}
	app.openShell(w, r, claims.Subject, service.Id, deploy.Service{Namespace: "proj-" + service.ProjectId, Name: service.ResourceName})
}

func (app *Application) openShell(w http.ResponseWriter, r *http.Request, user, id string, service deploy.Service) {
	if !app.shells.acquire(user, maxShells) {
		writeError(w, http.StatusTooManyRequests, "You have too many shells open. Close one and try again.", nil)
		return
	}
	defer app.shells.release(user)

	pod, err := app.Deploy.RunningPod(r.Context(), service)
	if errors.Is(err, kubernetes.ErrNotRunning) {
		writeError(w, http.StatusConflict, "That service isn't running, so there's nothing to connect to. Check its logs.", nil)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Couldn't look up the running service.", err)
		return
	}

	upgrader := app.newUpgrader()
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("shell upgrade failed", "err", err)
		return
	}
	defer ws.Close()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), maxShellTime)
	defer cancel()

	start := time.Now()
	slog.Info("shell opened", "user_id", user, "service_id", id, "pod", pod)
	runShell(ctx, ws, func(ctx context.Context, opts kubernetes.ExecOptions) error {
		return app.Deploy.Exec(ctx, service, pod, opts)
	})
	slog.Info("shell closed", "user_id", user, "service_id", id, "pod", pod, "duration", time.Since(start).Round(time.Millisecond))
}

type shellSocket struct {
	mu sync.Mutex
	ws *websocket.Conn
}

func (s *shellSocket) send(kind int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ws.WriteMessage(kind, data)
}

type shellOutput struct {
	socket *shellSocket
	stream byte
}

func (o shellOutput) Write(p []byte) (int, error) {
	if err := o.socket.send(websocket.BinaryMessage, append([]byte{o.stream}, p...)); err != nil {
		return 0, err
	}
	return len(p), nil
}

func runShell(ctx context.Context, ws *websocket.Conn, exec func(context.Context, kubernetes.ExecOptions) error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws.SetReadLimit(tunnelMessageLimit)
	socket := &shellSocket{ws: ws}

	var start shellStart
	_ = ws.SetReadDeadline(time.Now().Add(shellStartTimeout))
	if err := ws.ReadJSON(&start); err != nil {
		return
	}
	alive, stop := keepAlive(ws, cancel)
	defer stop()

	stdin, stdinWriter := io.Pipe()
	defer stdin.Close()
	resize := make(chan kubernetes.TerminalSize, 1)
	if start.Cols > 0 && start.Rows > 0 {
		resize <- kubernetes.TerminalSize{Width: start.Cols, Height: start.Rows}
	}

	// Closing the socket ends this goroutine, and it ends the command when the
	// client goes away.
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		defer close(resize)
		defer stdinWriter.Close()
		for {
			_ = alive()
			kind, data, err := ws.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.BinaryMessage {
				// A command that closed its stdin can still be running.
				_, _ = stdinWriter.Write(data)
				continue
			}
			var input shellInput
			if json.Unmarshal(data, &input) != nil {
				return
			}
			if input.EOF {
				stdinWriter.Close()
			}
			if input.Cols > 0 && input.Rows > 0 {
				// Only the latest size matters.
				select {
				case <-resize:
				default:
				}
				resize <- kubernetes.TerminalSize{Width: input.Cols, Height: input.Rows}
			}
		}
	}()

	err := exec(ctx, kubernetes.ExecOptions{
		Command: start.command(),
		Stdin:   stdin,
		Stdout:  shellOutput{socket, shellStdout},
		Stderr:  shellOutput{socket, shellStderr},
		TTY:     start.TTY,
		Resize:  resize,
	})
	stdin.Close()
	if ctx.Err() == nil {
		end, _ := json.Marshal(shellResult(start, err))
		_ = socket.send(websocket.TextMessage, end)
		_ = ws.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(tunnelWriteTimeout))
		select {
		case <-done:
		case <-time.After(tunnelCloseTimeout):
		}
	}
	ws.Close()
	<-done
}

func shellResult(start shellStart, err error) shellEnd {
	exit := 0
	var exitErr utilexec.ExitError
	switch {
	case err == nil:
		return shellEnd{Exit: &exit}
	case errors.As(err, &exitErr) && exitErr.Exited():
		exit = exitErr.ExitStatus()
		return shellEnd{Exit: &exit}
	case strings.Contains(err.Error(), "executable file not found"), strings.Contains(err.Error(), "no such file or directory"):
		if len(start.Command) == 0 {
			return shellEnd{Error: "This container doesn't have a shell."}
		}
		return shellEnd{Error: "That command isn't in the container."}
	}
	slog.Error("shell failed", "err", err)
	return shellEnd{Error: "Couldn't run that in the container."}
}
