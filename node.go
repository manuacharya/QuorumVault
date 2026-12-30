package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/hashicorp/raft"
	bolt "github.com/hashicorp/raft-boltdb/v2"
)

var ids = []string{"A", "B", "C"}

type Config struct {
	Data                   string `json:"-"`
	Port, Limit, Threshold int
}

func addr(port int) string             { return "127.0.0.1:" + strconv.Itoa(port) }
func (c Config) http(id string) string { return addr(c.Port + 1 + int(id[0]-'A')) }
func (c Config) peer(id string) string { return addr(c.Port + 4 + int(id[0]-'A')) }
func (c Config) raftConfig(id string) *raft.Config {
	rc := raft.DefaultConfig()
	rc.LocalID = raft.ServerID(id)
	rc.HeartbeatTimeout = 600 * time.Millisecond
	rc.ElectionTimeout = 600 * time.Millisecond
	rc.LeaderLeaseTimeout = 300 * time.Millisecond
	rc.SnapshotInterval = 5 * time.Second
	rc.SnapshotThreshold = uint64(c.Threshold)
	rc.TrailingLogs = 32
	rc.LogLevel = "ERROR"
	rc.LogOutput = io.Discard
	return rc
}

// Only a fresh workspace can be initialized. A partial bootstrap fails closed.
func (c Config) prepare() error {
	path := filepath.Join(c.Data, "cluster.json")
	b, err := os.ReadFile(path)
	if err == nil {
		if string(b) != string(encode(c)) {
			return errors.New("workspace configuration differs from cluster.json")
		}
		for _, id := range ids {
			identity, e := os.ReadFile(filepath.Join(c.Data, id, "identity"))
			if e != nil || string(identity) != id {
				return fmt.Errorf("missing or invalid identity for %s", id)
			}
			if info, e := os.Stat(filepath.Join(c.Data, id, "raft.db")); e != nil || info.Size() == 0 {
				return fmt.Errorf("missing store for %s", id)
			}
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	files, err := os.ReadDir(c.Data)
	if err != nil {
		return err
	}
	if len(files) != 0 {
		return errors.New("refusing to bootstrap non-empty workspace without manifest")
	}
	var voters raft.Configuration
	for _, id := range ids {
		voters.Servers = append(voters.Servers, raft.Server{ID: raft.ServerID(id), Address: raft.ServerAddress(c.peer(id)), Suffrage: raft.Voter})
	}
	for _, id := range ids {
		dir := filepath.Join(c.Data, id)
		if err = os.Mkdir(dir, 0700); err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(dir, "identity"), []byte(id), 0600); err != nil {
			return err
		}
		db, e := bolt.NewBoltStore(filepath.Join(dir, "raft.db"))
		if e != nil {
			return e
		}
		snaps, e := raft.NewFileSnapshotStore(dir, 2, io.Discard)
		if e == nil {
			e = raft.BootstrapCluster(c.raftConfig(id), db, db, snaps, nil, voters)
		}
		closeErr := db.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return os.WriteFile(path, encode(c), 0600)
}

type Status struct {
	ID, Role, Leader                                                                  string
	Online, Isolated                                                                  bool
	Term, Log, Commit, Applied, Snapshot, First, Revision, Restores, Requests, Errors uint64
	Records, Receipts                                                                 int
	Uptime, Latency, RestoreMS                                                        float64
}
type node struct {
	id                      string
	r                       *raft.Raft
	db                      *bolt.BoltStore
	fsm                     *Machine
	network                 *gate
	start                   time.Time
	requests, errs, elapsed atomic.Uint64
}

func (n *node) status() Status {
	s := n.r.Stats()
	num := func(k string) uint64 { v, _ := strconv.ParseUint(s[k], 10, 64); return v }
	_, leader := n.r.LeaderWithID()
	first, _ := n.db.FirstIndex()
	requests := n.requests.Load()
	n.fsm.mu.RLock()
	defer n.fsm.mu.RUnlock()
	return Status{ID: n.id, Online: true, Role: s["state"], Leader: string(leader), Isolated: n.network.closed(), Term: num("term"), Log: num("last_log_index"), Commit: num("commit_index"), Applied: num("applied_index"), Snapshot: num("last_snapshot_index"), First: first, Revision: n.fsm.state.Revision, Records: len(n.fsm.state.Records), Receipts: len(n.fsm.state.History), Restores: n.fsm.restored, RestoreMS: ms(n.fsm.restoreTime), Requests: requests, Errors: n.errs.Load(), Latency: float64(n.elapsed.Load()) / 1e6 / float64(max(requests, 1)), Uptime: time.Since(n.start).Seconds()}
}
func ms(t time.Duration) float64 { return float64(t) / 1e6 }
func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func server(h http.Handler) *http.Server {
	slots := make(chan struct{}, 48)
	return &http.Server{ReadTimeout: 4 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192, Handler: http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.Host)
		if host != "127.0.0.1" && host != "localhost" {
			http.Error(w, "loopback required", 403)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			send(w, 503, Result{Code: "busy"})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		h.ServeHTTP(w, r)
	}))}
}
func (n *node) apply(c Command) Result {
	if !c.valid() {
		return Result{Code: "invalid"}
	}
	if n.r.State() != raft.Leader {
		return Result{ID: c.ID, Code: "not_leader"}
	}
	f := n.r.Apply(encode(c), 400*time.Millisecond)
	if err := f.Error(); err != nil {
		code := "unavailable"
		if c.mutation() {
			code = "ambiguous"
		}
		if errors.Is(err, raft.ErrNotLeader) || errors.Is(err, raft.ErrEnqueueTimeout) {
			code = "not_leader"
		}
		return Result{Code: code, ID: c.ID}
	}
	return f.Response().(Result)
}
func (n *node) handler(secret string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { send(w, 200, n.status()) })
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) { metrics(w, []Status{n.status()}) })
	private := http.NewServeMux()
	private.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { send(w, 200, n.status()) })
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault") != secret || secret == "" {
			http.Error(w, "forbidden", 403)
			return
		}
		private.ServeHTTP(w, r)
	}))
	private.HandleFunc("POST /apply", func(w http.ResponseWriter, r *http.Request) {
		var c Command
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&c) != nil {
			send(w, 400, Result{Code: "invalid"})
			return
		}
		start := time.Now()
		result := n.apply(c)
		n.elapsed.Add(uint64(time.Since(start)))
		n.requests.Add(1)
		if result.Code != "ok" {
			n.errs.Add(1)
		}
		send(w, 200, result)
	})
	private.HandleFunc("GET /digest", func(w http.ResponseWriter, r *http.Request) { send(w, 200, n.fsm.digest()) })
	private.HandleFunc("POST /snapshot", func(w http.ResponseWriter, r *http.Request) {
		err := n.r.Snapshot().Error()
		if err != nil && !errors.Is(err, raft.ErrNothingNewToSnapshot) {
			send(w, 500, err.Error())
			return
		}
		send(w, 200, n.status())
	})
	for _, action := range []string{"isolate", "heal"} {
		private.HandleFunc("POST /"+action, func(w http.ResponseWriter, r *http.Request) {
			n.network.set(action == "isolate")
			send(w, 200, n.status())
		})
	}
	return mux
}
func (c Config) runNode(ctx context.Context, id string) error {
	start := time.Now()
	dir := filepath.Join(c.Data, id)
	name, e := os.ReadFile(filepath.Join(dir, "identity"))
	if e != nil || string(name) != id {
		return errors.New("identity mismatch")
	}
	if _, e = os.Stat(filepath.Join(dir, "raft.db")); e != nil {
		return e
	}
	httpLn, e := net.Listen("tcp", c.http(id))
	if e != nil {
		return e
	}
	defer httpLn.Close()
	ln, e := net.Listen("tcp", c.peer(id))
	if e != nil {
		return e
	}
	g := &gate{Listener: ln, active: map[*stream]bool{}}
	transport := raft.NewNetworkTransport(g, 3, 2*time.Second, io.Discard)
	defer transport.Close()
	db, e := bolt.NewBoltStore(filepath.Join(dir, "raft.db"))
	if e != nil {
		return e
	}
	defer db.Close()
	snaps, e := raft.NewFileSnapshotStore(dir, 2, io.Discard)
	if e != nil {
		return e
	}
	if has, err := raft.HasExistingState(db, db, snaps); err != nil || !has {
		return errors.New("invalid existing Raft store")
	}
	fsm := newMachine(c.Limit)
	instance, e := raft.NewRaft(c.raftConfig(id), fsm, db, db, snaps, transport)
	if e != nil {
		return e
	}
	defer func() { instance.Shutdown().Error() }()
	n := &node{id: id, r: instance, db: db, fsm: fsm, network: g, start: start}
	srv := server(n.handler(os.Getenv("QV_TOKEN")))
	return serve(ctx, srv, httpLn)
}
func serve(ctx context.Context, s *http.Server, ln net.Listener) error {
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		timeout, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return s.Shutdown(timeout)
	}
}
