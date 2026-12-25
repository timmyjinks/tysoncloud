package server

import (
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

// tunnel copies bytes between a websocket and a TCP connection until either
// side ends, then closes both. Both ends ping: a peer that is stuck writing
// can't read, so it can't answer pings, but it can still send its own.
func tunnel(ws *websocket.Conn, conn net.Conn) (received, sent int64) {
	ws.SetReadLimit(tunnelMessageLimit)
	alive := func() error { return ws.SetReadDeadline(time.Now().Add(tunnelPeerTimeout)) }
	ws.SetPongHandler(func(string) error { return alive() })
	ws.SetPingHandler(func(data string) error {
		_ = ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(tunnelWriteTimeout))
		return alive()
	})

	stop := make(chan struct{})
	defer close(stop)
	go func() {
		ticker := time.NewTicker(tunnelPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				_ = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(tunnelWriteTimeout))
			}
		}
	}()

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
