package server

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	tunnelBufferSize   = 32 << 10
	tunnelMessageLimit = 1 << 20
	tunnelPingInterval = 30 * time.Second
	tunnelPeerTimeout  = 90 * time.Second
	tunnelWriteTimeout = 10 * time.Second
	tunnelCloseTimeout = 5 * time.Second
)

// keepAlive pings the peer until stop is called, and calls lost if that fails.
// alive must be called before every read; it gives the peer more time. Both
// ends ping: a peer that is stuck writing can't read, so it can't answer pings,
// but it can still send its own.
func keepAlive(ws *websocket.Conn, lost func()) (alive func() error, stop func()) {
	alive = func() error { return ws.SetReadDeadline(time.Now().Add(tunnelPeerTimeout)) }
	ws.SetPongHandler(func(string) error { return alive() })
	ws.SetPingHandler(func(data string) error {
		_ = ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(tunnelWriteTimeout))
		return alive()
	})

	stopped := make(chan struct{})
	go func() {
		ticker := time.NewTicker(tunnelPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-ticker.C:
				err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(tunnelWriteTimeout))
				if err != nil && !isTimeout(err) {
					lost()
					return
				}
			}
		}
	}()
	return alive, func() { close(stopped) }
}

// isTimeout reports a control write that gave up waiting for its turn, which
// doesn't mean the connection is broken.
func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// tunnel copies bytes between a websocket and a TCP connection until either
// side ends, then closes both.
func tunnel(ws *websocket.Conn, conn net.Conn) (received, sent int64) {
	ws.SetReadLimit(tunnelMessageLimit)
	alive, stop := keepAlive(ws, func() {
		ws.Close()
		conn.Close()
	})
	defer stop()

	done := make(chan int64, 1)
	go func() {
		var n int64
		defer func() {
			conn.Close()
			done <- n
		}()
		for {
			_ = alive()
			_, data, err := ws.ReadMessage()
			if err != nil {
				ws.Close()
				return
			}
			written, err := conn.Write(data)
			n += int64(written)
			if err != nil {
				return
			}
		}
	}()

	buf := make([]byte, tunnelBufferSize)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			if ws.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
				break
			}
			sent += int64(n)
		}
		if err != nil {
			break
		}
	}

	// Let the peer answer the close frame first: closing with unread data
	// would reset the connection and could drop the last bytes sent.
	_ = ws.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(tunnelWriteTimeout))
	timer := time.AfterFunc(tunnelCloseTimeout, func() {
		ws.Close()
		conn.Close()
	})
	defer timer.Stop()
	received = <-done
	ws.Close()
	return received, sent
}

// tunnelCounter limits how many tunnels each user has open.
type tunnelCounter struct {
	mu   sync.Mutex
	open map[string]int
}

func (c *tunnelCounter) acquire(user string, limit int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[user] >= limit {
		return false
	}
	if c.open == nil {
		c.open = map[string]int{}
	}
	c.open[user]++
	return true
}

func (c *tunnelCounter) release(user string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[user]--; c.open[user] <= 0 {
		delete(c.open, user)
	}
}
