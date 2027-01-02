package buildclaim

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

var ErrSuperseded = errors.New("superseded by a newer commit")

type Claims struct {
	arrivals atomic.Uint64
	mu       sync.Mutex
	latest   map[string]*Claim
}

type Claim struct {
	claims    *Claims
	key       string
	arrival   uint64
	turn      *sync.Mutex
	current   context.Context
	supersede context.CancelFunc
}

func (b *Claims) Arrive() uint64 {
	return b.arrivals.Add(1)
}

func (b *Claims) Claim(key string, arrival uint64) *Claim {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := &Claim{claims: b, key: key, arrival: arrival, turn: &sync.Mutex{}}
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
		b.latest = map[string]*Claim{}
	}
	b.latest[key] = c
	return c
}

func (b *Claims) Active() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.latest)
}

func (c *Claim) Release() {
	if c == nil {
		return
	}
	c.claims.mu.Lock()
	defer c.claims.mu.Unlock()
	if c.claims.latest[c.key] == c {
		delete(c.claims.latest, c.key)
	}
}

func (c *Claim) Superseded() bool {
	return c != nil && c.current.Err() != nil
}

func (c *Claim) BuildContext(parent context.Context) (context.Context, context.CancelFunc) {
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

func (c *Claim) IfCurrent(fn func()) bool {
	if c == nil {
		fn()
		return true
	}
	c.turn.Lock()
	defer c.turn.Unlock()
	if c.Superseded() {
		return false
	}
	fn()
	return true
}
