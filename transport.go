package main

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/raft"
)

// gate wraps just one voter's Raft transport. HTTP stays reachable during isolation.
type gate struct {
	net.Listener
	mu      sync.Mutex
	blocked bool
	active  map[*stream]bool
}

type stream struct {
	net.Conn
	owner *gate
}

func (c *stream) Close() error {
	c.owner.mu.Lock()
	delete(c.owner.active, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}

var isolated = errors.New("raft transport isolated")

func (g *gate) track(conn net.Conn, err error) (net.Conn, error) {
	if err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.blocked {
		conn.Close()
		return nil, isolated
	}
	s := &stream{conn, g}
	g.active[s] = true
	return s, nil
}

func (g *gate) Accept() (net.Conn, error) {
	for {
		s, e := g.track(g.Listener.Accept())
		if e != isolated {
			return s, e
		}
	}
}

func (g *gate) Dial(addr raft.ServerAddress, t time.Duration) (net.Conn, error) {
	if g.closed() {
		return nil, isolated
	}
	return g.track(net.DialTimeout("tcp", string(addr), t))
}

func (g *gate) closed() bool { g.mu.Lock(); defer g.mu.Unlock(); return g.blocked }

func (g *gate) set(block bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.blocked = block
	if block {
		for c := range g.active {
			c.Conn.Close()
			delete(g.active, c)
		}
	}
}
