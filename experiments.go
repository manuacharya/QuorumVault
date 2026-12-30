package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Sample struct {
	Attempts, OK, Rejected, Ambiguous int
	PerSecond, P50MS, P95MS           float64
}

type Report struct {
	At                                                                      time.Time
	Kind, Prefix, Before, After, Note                                       string
	Passed, Converged                                                       bool
	Writes, Reads                                                           Sample
	Clients, BeforeCrash, DuringElection, Missing, RetryChecks, RetryErrors int
	ElectionMS, ResumeMS, CatchUpMS, SnapshotMS, RestoreMS, RestartMS       float64
	FirstSuccess, MinorityResult                                            string
	SnapshotIndex, FirstLog                                                 uint64
	PeakRSSKiB                                                              int
}

func (m *manager) launch(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if !slices.Contains([]string{"traffic", "healthy", "failover", "quorum", "snapshot", "verify"}, kind) {
		send(w, 400, Result{Code: "invalid"})
		return
	}
	if !m.controls.TryLock() {
		send(w, 409, Result{Code: "busy"})
		return
	}
	defer m.controls.Unlock()
	v := m.current()
	if v.Running != "" {
		send(w, 409, Result{Code: "busy"})
		return
	}
	if kind != "traffic" && (v.Leader == "" || v.Available < 3) {
		send(w, 503, Result{Code: "restore_first"})
		return
	}
	m.lock.Lock()
	m.view.Running = kind
	m.lock.Unlock()
	m.work.Go(func() {
		report := m.experiment(kind)
		m.lock.Lock()
		defer m.lock.Unlock()
		runs := m.view.Runs
		m.view.Runs = append([]Report{report}, runs[:min(len(runs), 19)]...)
		m.view.Running = ""
		m.event("Experiment", "", kind+" · "+report.Note)
	})
	send(w, 202, Result{Code: "ok"})
}

func (m *manager) until(timeout time.Duration, fn func(View) bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && m.ctx.Err() == nil {
		if fn(m.current()) {
			return true
		}
		time.Sleep(40 * time.Millisecond)
	}
	return false
}

// State comparisons include the full receipt history, independent of log indexes.
func (m *manager) converged() bool {
	return m.until(8*time.Second, func(v View) bool {
		if v.Available != 3 || v.Leader == "" {
			return false
		}
		var hash string
		for i, n := range v.Nodes {
			if n.Leader != v.Leader || n.Revision != v.Nodes[0].Revision {
				return false
			}
			var h string
			if m.call(n.ID, "/digest", nil, &h) != nil || h == "" || i > 0 && h != hash {
				return false
			}
			hash = h
		}
		return true
	})
}

func sample(n, clients int, fn func(int) Result) Sample {
	start := time.Now()
	times := make([]time.Duration, n)
	results := make([]Result, n)
	var wg sync.WaitGroup
	for worker := range clients {
		wg.Go(func() {
			for i := worker; i < n; i += clients {
				t := time.Now()
				results[i] = fn(i)
				times[i] = time.Since(t)
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	s := Sample{Attempts: n}
	latencies := make([]time.Duration, 0, n)
	for i, out := range results {
		switch out.Code {
		case "ok":
			s.OK++
			latencies = append(latencies, times[i])
		case "ambiguous":
			s.Ambiguous++
		default:
			s.Rejected++
		}
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	if s.OK > 0 {
		s.P50MS = ms(latencies[(s.OK*50-1)/100])
		s.P95MS = ms(latencies[(s.OK*95-1)/100])
		s.PerSecond = float64(s.OK) / elapsed.Seconds()
	}
	return s
}

func (m *manager) rss() int {
	pids := []int{os.Getpid()}
	m.fleet.mu.Lock()
	for _, p := range m.children {
		pids = append(pids, p.cmd.Process.Pid)
	}
	m.fleet.mu.Unlock()
	total := 0
	for _, pid := range pids {
		b, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
		for line := range strings.SplitSeq(string(b), "\n") {
			if strings.HasPrefix(line, "VmRSS:") {
				k, _ := strconv.Atoi(strings.Fields(line)[1])
				total += k
			}
		}
	}
	return total
}

func (m *manager) experiment(kind string) (r Report) {
	r = Report{At: time.Now().UTC(), Kind: kind, Prefix: "test." + randomID()[:10], Before: m.current().Leader, Note: "Check failed"}
	var peak atomic.Int64
	stop := make(chan struct{})
	go func() {
		for {
			peak.Store(max(peak.Load(), int64(m.rss())))
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	defer func() {
		close(stop)
		r.PeakRSSKiB = int(max(peak.Load(), int64(m.rss())))
		r.After = m.current().Leader
	}()
	cmd := func(i int) Command {
		k := fmt.Sprintf("%s.%03d", r.Prefix, i)
		return Command{Op: "put", Key: k, Value: "replicated value " + k, ID: k}
	}
	get := func(i int) Result { return m.execute(Command{Op: "get", Key: cmd(i).Key}) }
	if kind == "healthy" {
		r.Clients = 5
		revisions := make([]uint64, 500)
		r.Writes = sample(500, r.Clients, func(i int) Result { out := m.execute(cmd(i)); revisions[i] = out.Revision; return out })
		r.Reads = sample(500, r.Clients, func(i int) Result {
			res := get(i)
			if res.Record == nil || res.Record.Revision != revisions[i] || res.Record.Value != cmd(i).Value {
				return Result{Code: "mismatch"}
			}
			return res
		})
		r.Missing = r.Writes.OK - r.Reads.OK
		if r.Writes.OK != 500 || r.Missing != 0 {
			r.Note = "Workload incomplete · check capacity"
			return
		}
	} else if kind == "traffic" {
		r.Clients = 1
		r.Writes = sample(120, 1, func(i int) Result {
			select {
			case <-time.After(100 * time.Millisecond):
			case <-m.ctx.Done():
				return Result{Code: "cancelled"}
			}
			return m.execute(cmd(i))
		})
		r.Passed = r.Writes.OK > 0
		r.Note = fmt.Sprintf("%d of 120 acknowledged", r.Writes.OK)
		return
	} else if kind == "failover" {
		r.Clients = 1
		defer m.start(r.Before)
		var crash time.Time
		acks := map[int]uint64{}
		uncertain := []int{}
		r.Writes = sample(100, 1, func(i int) Result {
			if i == 10 {
				r.BeforeCrash = len(acks)
				crash = time.Now()
				m.stop(r.Before, true)
			}
			if i >= 10 {
				time.Sleep(40 * time.Millisecond)
				leader := m.current().Leader
				if r.ElectionMS == 0 {
					if leader != "" && leader != r.Before {
						r.ElectionMS = ms(time.Since(crash))
					} else {
						r.DuringElection++
					}
				}
			}
			out := m.execute(cmd(i))
			if out.Code == "ok" {
				acks[i] = out.Revision
				if i >= 10 && r.ResumeMS == 0 {
					r.ResumeMS = ms(time.Since(crash))
					r.FirstSuccess = out.ID
				}
			} else if out.Code == "ambiguous" {
				uncertain = append(uncertain, i)
			}
			return out
		})
		start := time.Now()
		if m.start(r.Before) != nil || !m.converged() {
			r.Note = "Follower did not converge"
			return
		}
		r.CatchUpMS = ms(time.Since(start))
		for i, rev := range acks {
			row := get(i).Record
			if row == nil || row.Revision != rev || row.Value != cmd(i).Value {
				r.Missing++
			}
			r.RetryChecks++
			if retry := m.execute(cmd(i)); retry.Code != "ok" || retry.Revision != rev {
				r.RetryErrors++
			}
		}
		for _, i := range uncertain {
			first := m.execute(cmd(i))
			second := m.execute(cmd(i))
			r.RetryChecks++
			if first.Code != "ok" || second.Code != first.Code || second.Revision != first.Revision {
				r.RetryErrors++
			}
		}
		if r.Missing+r.RetryErrors != 0 || r.ResumeMS == 0 || r.ElectionMS == 0 || r.BeforeCrash != 10 {
			return
		}
	} else if kind == "quorum" {
		for _, id := range ids {
			if id != r.Before {
				m.stop(id, true)
				defer m.start(id)
			}
		}
		var out Result
		if m.call(r.Before, "/apply", cmd(0), &out) != nil {
			r.Note = "Minority probe inconclusive"
			return
		}
		r.MinorityResult = out.Code
		start := time.Now()
		for _, id := range ids {
			if m.start(id) != nil {
				return
			}
		}
		if !m.until(8*time.Second, func(v View) bool { return v.Available == 3 && v.Leader != "" && m.execute(cmd(1)).Code == "ok" }) {
			return
		}
		r.ResumeMS = ms(time.Since(start))
		if out.Code != "not_leader" && out.Code != "ambiguous" && out.Code != "unavailable" {
			return
		}
	} else if kind == "snapshot" {
		id := "A"
		if id == r.Before {
			id = "B"
		}
		old := m.execute(cmd(0))
		if old.Code != "ok" || !m.converged() {
			return
		}
		var s Status
		t := time.Now()
		if m.call(id, "/snapshot", true, &s) != nil || s.Snapshot == 0 {
			return
		}
		r.SnapshotMS = ms(time.Since(t))
		r.SnapshotIndex = s.Snapshot
		r.FirstLog = s.First
		m.stop(id, true)
		defer m.start(id)
		fresh := m.execute(cmd(1))
		t = time.Now()
		if m.start(id) != nil || fresh.Code != "ok" {
			return
		}
		if !m.until(8*time.Second, func(v View) bool { return m.call(id, "/status", nil, &s) == nil && s.Restores > 0 }) {
			return
		}
		r.RestoreMS = s.RestoreMS
		r.RestartMS = ms(time.Since(t))
		if !m.converged() {
			return
		}
		r.CatchUpMS = ms(time.Since(t))
		if row := get(0).Record; row == nil || row.Revision != old.Revision || m.execute(cmd(0)).Revision != old.Revision {
			return
		}
		if row := get(1).Record; row == nil || row.Revision != fresh.Revision {
			return
		}
	} else if kind == "verify" {
		if m.execute(Command{Op: "list"}).Code != "ok" {
			return
		}
	}
	r.Converged = m.converged()
	r.Passed = r.Converged
	if r.Passed {
		r.Note = "All three states match"
	} else {
		r.Note = "State mismatch or node offline"
	}
	return
}
