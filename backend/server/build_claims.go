package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

var errBuildSuperseded = errors.New("superseded by a newer commit")

type buildClaims struct {
	arrivals atomic.Uint64
	mu       sync.Mutex
	latest   map[string]*buildClaim
}

type buildClaim struct {
	claims    *buildClaims
	key       string
	arrival   uint64
	turn      *sync.Mutex
	current   context.Context
	supersede context.CancelFunc
}

func (b *buildClaims) arrive() uint64 {
	return b.arrivals.Add(1)
}

func (b *buildClaims) claim(key string, arrival uint64) *buildClaim {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := &buildClaim{claims: b, key: key, arrival: arrival, turn: &sync.Mutex{}}
	c.current, c.supersede = context.WithCancel(context.Background())
	if other, ok := b.latest[key]; ok {
		c.turn = other.turn
		if other.arrival > arrival {
			c.supersede()
			return c
		}
		other.supersede()
	}
	if b.latest == nil {
		b.latest = map[string]*buildClaim{}
	}
	b.latest[key] = c
	return c
}

func (c *buildClaim) release() {
	if c == nil {
		return
	}
	c.claims.mu.Lock()
	defer c.claims.mu.Unlock()
	if c.claims.latest[c.key] == c {
		delete(c.claims.latest, c.key)
	}
}

func (c *buildClaim) superseded() bool {
	return c != nil && c.current.Err() != nil
}

func (c *buildClaim) buildContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	if c == nil {
		return ctx, cancel
	}
	stop := context.AfterFunc(c.current, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (c *buildClaim) ifCurrent(fn func()) bool {
	if c == nil {
		fn()
		return true
	}
	c.turn.Lock()
	defer c.turn.Unlock()
	if c.superseded() {
		return false
	}
	fn()
	return true
}
