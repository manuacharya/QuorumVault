package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"
)

type Event struct {
	At                    time.Time
	Source, Node, Message string
}

type View struct {
	Nodes                                                   [3]Status
	Available, Online, Majority, Limit                      int
	Leader                                                  string
	Quorum                                                  bool
	Events                                                  []Event
	Writes, Reads, Rejected, Ambiguous, Changes, Recoveries uint64
	Rate                                                    float64
	Rates                                                   []float64
	Running                                                 string
	Runs                                                    []Report
}

type manager struct {
	fleet
	cfg      Config
	ctx      context.Context
	cancel   context.CancelFunc
	client   *http.Client
	lock     sync.RWMutex
	view     View
	controls sync.Mutex
	work     sync.WaitGroup
}

func newManager(c Config, exe string) *manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &manager{cfg: c, ctx: ctx, cancel: cancel, client: &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 12, MaxConnsPerHost: 32}}, fleet: fleet{exe: exe, secret: randomID(), children: map[string]*child{}}}
	m.view.Majority = 2
	m.view.Limit = c.Limit
	for i, id := range ids {
		m.view.Nodes[i].ID = id
	}
	return m
}

func (m *manager) call(id, path string, body, out any) error {
	method := "GET"
	var b io.Reader
	if body != nil {
		method = "POST"
		b = bytes.NewReader(encode(body))
	}
	ctx := m.ctx
	if path == "/status" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 400*time.Millisecond)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+m.cfg.http(id)+path, b)
	if err != nil {
		return err
	}
	req.Header.Set("X-Vault", m.secret)
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s: %s", id, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (m *manager) current() View { m.lock.RLock(); defer m.lock.RUnlock(); return m.view }

func (m *manager) record(source, id, text string) {
	m.lock.Lock()
	defer m.lock.Unlock()
	m.event(source, id, text)
}

func (m *manager) event(source, id, text string) {
	e := m.view.Events
	m.view.Events = append([]Event{{time.Now().UTC(), source, id, text}}, e[:min(79, len(e))]...)
}

func (m *manager) poll() {
	var nodes [3]Status
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			var n Status
			if m.call(id, "/status", nil, &n) != nil || n.ID != id {
				n = Status{ID: id}
			}
			nodes[i] = n
		})
	}
	wg.Wait()
	m.lock.Lock()
	defer m.lock.Unlock()
	v := &m.view
	v.Online = 0
	v.Available = 0
	leader := ""
	for i, n := range nodes {
		old := v.Nodes[i]
		if n.Online != old.Online {
			if !n.Online {
				m.event("Health", n.ID, "Node unavailable")
			} else {
				m.event("Health", n.ID, "HTTP online")
			}
		}
		if !n.Online {
			continue
		}
		v.Online++
		if !n.Isolated {
			v.Available++
			if n.Role == "Leader" && n.Leader == n.ID {
				leader = n.ID
			}
		}
		if n.Role != old.Role || n.Term != old.Term {
			m.event("Raft", n.ID, fmt.Sprintf("%s · term %d", n.Role, n.Term))
		}
		if n.Snapshot > old.Snapshot {
			m.event("Raft", n.ID, fmt.Sprintf("Snapshot at index %d", n.Snapshot))
		}
		if n.Restores > old.Restores {
			m.event("Storage", n.ID, fmt.Sprintf("Snapshot restored in %.2f ms", n.RestoreMS))
		}
	}
	v.Nodes = nodes
	v.Quorum = v.Available >= 2
	// Only route to a self-reported leader corroborated by a second voter.
	votes := 0
	for _, n := range nodes {
		if n.Online && !n.Isolated && n.Leader == leader {
			votes++
		}
	}
	if votes < 2 {
		leader = ""
	}
	if v.Leader != leader {
		if leader != "" {
			v.Changes++
			m.event("Routing", leader, "Leader confirmed by majority")
		} else {
			m.event("Routing", "", "Awaiting majority leadership")
		}
	}
	v.Leader = leader
}

func (m *manager) observe() {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	last := time.Now()
	var total uint64
	seen, down := [3]bool{}, [3]bool{}
	for m.ctx.Err() == nil {
		m.poll()
		m.lock.Lock()
		v := &m.view
		if d := time.Since(last); d >= time.Second {
			count := v.Writes + v.Reads
			v.Rate = float64(count-total) / d.Seconds()
			rates := v.Rates
			v.Rates = append(slices.Clone(rates[max(0, len(rates)-59):]), v.Rate)
			total = count
			last = time.Now()
		}
		var revision uint64
		for _, n := range v.Nodes {
			if n.ID == v.Leader {
				revision = n.Revision
			}
		}
		for i, n := range v.Nodes {
			if !n.Online || n.Isolated {
				down[i] = seen[i]
				continue
			}
			seen[i] = true
			if down[i] && v.Leader != "" && n.Revision == revision && n.Leader == v.Leader {
				down[i] = false
				v.Recoveries++
				m.event("Recovery", n.ID, fmt.Sprintf("Matched leader revision %d", revision))
			}
		}
		m.lock.Unlock()
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *manager) execute(c Command) Result {
	out := Result{Code: "unavailable", ID: c.ID}
	if !c.valid() {
		out.Code = "invalid"
		return out
	}
	id := m.current().Leader
	if id != "" {
		if err := m.call(id, "/apply", c, &out); err != nil {
			out = Result{Code: "unavailable", ID: c.ID}
			if c.mutation() {
				out.Code = "ambiguous"
			}
		}
	}
	m.lock.Lock()
	defer m.lock.Unlock()
	if out.Code == "ok" {
		if c.mutation() {
			m.view.Writes++
		} else {
			m.view.Reads++
		}
	} else if out.Code == "ambiguous" {
		m.view.Ambiguous++
	} else {
		m.view.Rejected++
	}
	return out
}

func metrics(w http.ResponseWriter, nodes []Status) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, n := range nodes {
		for name, val := range map[string]any{"up": bit(n.Online), "leader": bit(n.Role == "Leader"), "isolated": bit(n.Isolated), "term": n.Term, "log_index": n.Log, "commit_index": n.Commit, "applied_index": n.Applied, "snapshot_index": n.Snapshot, "requests_total": n.Requests, "errors_total": n.Errors, "request_mean_ms": n.Latency, "uptime_seconds": n.Uptime, "revision": n.Revision, "records": n.Records} {
			fmt.Fprintf(w, "quorumvault_%s{node=%q} %v\n", name, n.ID, val)
		}
	}
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}
