package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/timmyjinks/tysoncloud/kubernetes"
	utilexec "k8s.io/client-go/util/exec"
)

func startShell(t *testing.T, start shellStart, exec func(context.Context, kubernetes.ExecOptions) error) (*websocket.Conn, <-chan struct{}) {
	t.Helper()
	app, done := &Application{}, make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		upgrader := app.newUpgrader()
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		runShell(context.Background(), ws, exec)
	}))
	t.Cleanup(srv.Close)
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := ws.WriteJSON(start); err != nil {
		t.Fatal(err)
	}
	return ws, done
}

func readShell(t *testing.T, ws *websocket.Conn) (stdout, stderr string, end shellEnd) {
	t.Helper()
	for {
		kind, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("no shellEnd: %v", err)
		}
		switch {
		case kind == websocket.TextMessage:
			if err := json.Unmarshal(data, &end); err != nil {
				t.Fatal(err)
			}
			return stdout, stderr, end
		case data[0] == shellStdout:
			stdout += string(data[1:])
		case data[0] == shellStderr:
			stderr += string(data[1:])
		}
	}
}

func TestShellRunsCommand(t *testing.T) {
	ws, done := startShell(t, shellStart{Command: []string{"cat", "-"}}, func(_ context.Context, o kubernetes.ExecOptions) error {
		if !reflect.DeepEqual(o.Command, []string{"cat", "-"}) || o.TTY {
			t.Errorf("options = %+v", o)
		}
		in, err := io.ReadAll(o.Stdin)
		fmt.Fprintf(o.Stdout, "got %s", in)
		fmt.Fprint(o.Stderr, "warning")
		return errors.Join(err, utilexec.CodeExitError{Err: errors.New("exit 3"), Code: 3})
	})
	_ = ws.WriteMessage(websocket.BinaryMessage, []byte("some "))
	_ = ws.WriteMessage(websocket.BinaryMessage, []byte("input"))
	_ = ws.WriteJSON(shellInput{EOF: true})
	stdout, stderr, end := readShell(t, ws)
	if stdout != "got some input" || stderr != "warning" || end.Exit == nil || *end.Exit != 3 {
		t.Errorf("stdout %q, stderr %q, end %+v", stdout, stderr, end)
	}
	_, _, _ = ws.ReadMessage()
	waitClosed(t, done)
}

func TestShellTerminal(t *testing.T) {
	ws, _ := startShell(t, shellStart{TTY: true, Term: "xterm; reboot", Cols: 80, Rows: 24}, func(_ context.Context, o kubernetes.ExecOptions) error {
		if !o.TTY || o.Command[0] != "sh" || o.Command[len(o.Command)-1] != "xterm; reboot" || strings.Contains(o.Command[2], "reboot") {
			t.Errorf("options = %+v", o)
		}
		if size := <-o.Resize; size != (kubernetes.TerminalSize{Width: 80, Height: 24}) {
			t.Errorf("first size = %+v", size)
		}
		fmt.Fprint(o.Stdout, "$ ")
		if size := <-o.Resize; size != (kubernetes.TerminalSize{Width: 120, Height: 40}) {
			t.Errorf("second size = %+v", size)
		}
		line, _ := bufio.NewReader(o.Stdin).ReadString('\r')
		fmt.Fprint(o.Stdout, line)
		return nil
	})
	if _, data, err := ws.ReadMessage(); err != nil || string(data) != "\x01$ " {
		t.Fatalf("prompt = %q, %v", data, err)
	}
	_ = ws.WriteJSON(shellInput{Cols: 120, Rows: 40})
	_ = ws.WriteMessage(websocket.BinaryMessage, []byte("exit\r"))
	if stdout, _, end := readShell(t, ws); stdout != "exit\r" || end.Exit == nil || *end.Exit != 0 {
		t.Errorf("stdout %q, end %+v", stdout, end)
	}
}

func TestShellStopsWhenClientLeaves(t *testing.T) {
	ws, done := startShell(t, shellStart{TTY: true}, func(ctx context.Context, _ kubernetes.ExecOptions) error {
		<-ctx.Done()
		return ctx.Err()
	})
	ws.Close()
	waitClosed(t, done)
}

func TestShellResult(t *testing.T) {
	missing := errors.New(`Internal error: OCI runtime exec failed: exec: "sh": executable file not found in $PATH`)
	for _, tt := range []struct {
		start shellStart
		err   error
		want  string
	}{
		{shellStart{}, missing, "This container doesn't have a shell."},
		{shellStart{Command: []string{"nope"}}, missing, "That command isn't in the container."},
		{shellStart{}, errors.New("dial tcp 10.0.0.1:443: secret detail"), "Couldn't run that in the container."},
	} {
		if got := shellResult(tt.start, tt.err); got.Exit != nil || got.Error != tt.want {
			t.Errorf("%v: %+v, want %q", tt.err, got, tt.want)
		}
	}
}
