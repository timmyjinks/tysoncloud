package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/timmyjinks/tysoncloud/config"
	"github.com/timmyjinks/tysoncloud/store"
)

// startTunnel returns the client's websocket and the database's end of the
// TCP connection.
func startTunnel(t *testing.T) (*websocket.Conn, net.Conn, <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	app, done := &Application{}, make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Error(err)
			return
		}
		upgrader := app.newUpgrader()
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		tunnel(ws, conn)
	}))
	t.Cleanup(srv.Close)

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	db, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return ws, db, done
}

func waitClosed(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the tunnel didn't close")
	}
}

func TestTunnelCopiesBothWays(t *testing.T) {
	ws, db, done := startTunnel(t)
	payload := make([]byte, 3<<20)
	_, _ = rand.Read(payload)

	go func() {
		for chunk := payload; len(chunk) > 0; {
			n := min(len(chunk), 50_000)
			_ = ws.WriteMessage(websocket.BinaryMessage, chunk[:n])
			chunk = chunk[n:]
		}
	}()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(db, got); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("client to database: err %v, equal %v", err, bytes.Equal(got, payload))
	}

	go func() {
		_, _ = db.Write(payload)
		db.Close()
	}()
	var back bytes.Buffer
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			if !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
				t.Errorf("end of stream: %v", err)
			}
			break
		}
		back.Write(data)
	}
	if !bytes.Equal(back.Bytes(), payload) {
		t.Errorf("database to client: got %d bytes, want %d", back.Len(), len(payload))
	}
	waitClosed(t, done)
}

func TestTunnelClosesDatabaseWhenClientLeaves(t *testing.T) {
	ws, db, done := startTunnel(t)
	ws.Close()
	if _, err := db.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Errorf("database read: %v, want EOF", err)
	}
	waitClosed(t, done)
}

func TestTunnelCounter(t *testing.T) {
	var c tunnelCounter
	if !c.acquire("a", 2) || !c.acquire("a", 2) || c.acquire("a", 2) || !c.acquire("b", 2) {
		t.Fatal("limit isn't applied per user")
	}
	c.release("a")
	if !c.acquire("a", 2) {
		t.Fatal("a released slot can't be reused")
	}
	c.release("a")
	c.release("a")
	c.release("b")
	if len(c.open) != 0 {
		t.Fatalf("left over: %v", c.open)
	}
}

func TestDatabaseProxyRequiresAuth(t *testing.T) {
	f := newFakeClerk(t)
	router := Mount(&Application{Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}}})
	for name, protocol := range map[string]string{
		"no token":        "",
		"bad token":       "bearer, nope",
		"other oauth app": "bearer, " + f.token(t, "at+jwt", jwt.MapClaims{"client_id": "other"}),
	} {
		req := httptest.NewRequest(http.MethodGet, "/projects/p1/databases/d1/proxy", nil)
		if protocol != "" {
			req.Header.Set("Sec-WebSocket-Protocol", protocol)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, rec.Code)
		}
	}
}

func TestIntegrationDatabaseProxy(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := store.New(pool)

	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	user := "user_" + hex.EncodeToString(suffix)
	project := func(name string) store.ProjectsTable {
		p, err := s.CreateProject(user, name+"-"+hex.EncodeToString(suffix))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.DeleteProject(user, p.Id) })
		return p
	}
	p, other := project("proxy"), project("other")
	d, err := s.CreateDatabase(user, p.Id, "main", "postgres", 5432, 1)
	if err != nil {
		t.Fatal(err)
	}

	f := newFakeClerk(t)
	var dialed string
	var dialErr error
	app := &Application{
		Store:  s,
		Config: config.Config{Server: config.Server{ClerkOAuthClientID: testOAuthClient}},
		dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = addr
			if dialErr != nil {
				return nil, dialErr
			}
			near, far := net.Pipe()
			go func() { _, _ = io.Copy(far, far) }()
			return near, nil
		},
	}
	srv := httptest.NewServer(Mount(app))
	t.Cleanup(srv.Close)
	connect := func(user, project, database string) (*websocket.Conn, int) {
		dialer := websocket.Dialer{Subprotocols: []string{"bearer", f.token(t, "at+jwt", jwt.MapClaims{"client_id": testOAuthClient, "sub": user})}}
		ws, res, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/projects/"+project+"/databases/"+database+"/proxy", nil)
		if res == nil {
			t.Fatal(err)
		}
		return ws, res.StatusCode
	}

	for name, args := range map[string][3]string{
		"another user":     {"someone-else", p.Id, d.Id},
		"wrong project":    {user, other.Id, d.Id},
		"missing database": {user, p.Id, "00000000-0000-4000-8000-000000000000"},
	} {
		if _, code := connect(args[0], args[1], args[2]); code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", name, code)
		}
	}
	if dialed != "" {
		t.Errorf("dialed %s for a rejected request", dialed)
	}

	dialErr = errors.New("dial tcp: connection refused")
	if _, code := connect(user, p.Id, d.Id); code != http.StatusBadGateway {
		t.Errorf("unreachable database: status = %d, want 502", code)
	}
	dialErr = nil

	ws, code := connect(user, p.Id, d.Id)
	if code != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", code)
	}
	defer ws.Close()
	if want := d.InternalDomain + ":5432"; dialed != want {
		t.Errorf("dialed %s, want %s", dialed, want)
	}
	if err := ws.WriteMessage(websocket.BinaryMessage, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, data, err := ws.ReadMessage(); err != nil || string(data) != "ping" {
		t.Errorf("echo = %q, %v", data, err)
	}
}
