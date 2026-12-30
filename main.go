package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const version = "1.0.0"

func randomID() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }

func main() {
	var c Config
	flag.IntVar(&c.Port, "port", 8700, "dashboard base port (uses seven consecutive ports)")
	flag.IntVar(&c.Limit, "limit", 4096, "record limit (1–4096)")
	flag.IntVar(&c.Threshold, "threshold", 2048, "Raft snapshot threshold (64–8192 entries)")
	flag.StringVar(&c.Data, "data", "data", "cluster workspace")
	nodeID := flag.String("node", "", "internal voter role")
	show := flag.Bool("version", false, "show version")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if c.Port < 1024 || c.Port > 65529 || c.Limit < 1 || c.Limit > 4096 || c.Threshold < 64 || c.Threshold > 8192 {
		log.Fatal("flags outside supported ranges")
	}
	var err error
	if *nodeID == "" {
		err = c.run(ctx)
	} else if slices.Contains(ids, *nodeID) && os.Getenv("QV_TOKEN") != "" {
		err = c.runNode(ctx, *nodeID)
	} else {
		err = fmt.Errorf("invalid internal role")
	}
	if err != nil {
		log.Fatal(err)
	}
}

func (c Config) run(ctx context.Context) error {
	if err := os.MkdirAll(c.Data, 0700); err != nil {
		return err
	}
	dir, err := os.Open(c.Data)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("workspace busy: %w", err)
	}
	ln, err := net.Listen("tcp", addr(c.Port))
	if err != nil {
		return err
	}
	defer ln.Close()
	// Check for occupied voter ports before touching persistent storage.
	for i := 1; i <= 6; i++ {
		l, e := net.Listen("tcp", addr(c.Port+i))
		if e != nil {
			return e
		}
		l.Close()
	}
	if err = c.prepare(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m := newManager(c, exe)
	defer m.shutdown()
	for _, id := range ids {
		if err = m.start(id); err != nil {
			return err
		}
	}
	go m.observe()
	log.Printf("QuorumVault %s · http://%s", version, ln.Addr())
	return serve(ctx, server(m.handler()), ln)
}

type child struct {
	cmd  *exec.Cmd
	done chan struct{}
}

type fleet struct {
	mu          sync.Mutex
	children    map[string]*child
	closing     bool
	exe, secret string
}

func (m *manager) start(id string) error {
	m.fleet.mu.Lock()
	defer m.fleet.mu.Unlock()
	if !slices.Contains(ids, id) || m.fleet.closing {
		return fmt.Errorf("unavailable node")
	}
	if m.children[id] != nil {
		return nil
	}
	c := m.cfg
	cmd := exec.Command(m.exe, "-node", id, "-port", strconv.Itoa(c.Port), "-data", filepath.Clean(c.Data), "-limit", strconv.Itoa(c.Limit), "-threshold", strconv.Itoa(c.Threshold))
	cmd.Env = append(os.Environ(), "QV_TOKEN="+m.secret)
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		return err
	}
	p := &child{cmd, make(chan struct{})}
	m.children[id] = p
	m.record("Control", id, "Process started")
	go func() {
		err := cmd.Wait()
		m.fleet.mu.Lock()
		delete(m.children, id)
		m.fleet.mu.Unlock()
		if err != nil {
			m.record("Process", id, "Process exited · "+err.Error())
		}
		close(p.done)
	}()
	return nil
}

func (m *manager) stop(id string, crash bool) {
	m.fleet.mu.Lock()
	p := m.children[id]
	m.fleet.mu.Unlock()
	if p == nil {
		return
	}
	if crash {
		m.record("Control", id, "Crash requested")
		p.cmd.Process.Kill()
	} else {
		p.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		p.cmd.Process.Kill()
		<-p.done
	}
}

func (m *manager) shutdown() {
	m.cancel()
	m.fleet.mu.Lock()
	m.fleet.closing = true
	m.fleet.mu.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { m.stop(id, false) })
	}
	wg.Wait()
	m.work.Wait()
	m.client.CloseIdleConnections()
}
