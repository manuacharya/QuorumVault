package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test binary doubles as the real node executable, including under -race.
func TestMain(t *testing.M) {
	if os.Getenv("QV_TOKEN") != "" {
		main()
		return
	}
	os.Exit(t.Run())
}

func testPort(t *testing.T) int {
	for range 100 {
		port := 20000 + rand.IntN(30000)
		var ls []net.Listener
		for i := range 7 {
			l, e := net.Listen("tcp", addr(port+i))
			if e != nil {
				break
			}
			ls = append(ls, l)
		}
		for _, l := range ls {
			l.Close()
		}
		if len(ls) == 7 {
			return port
		}
	}
	t.Fatal("no ports")
	return 0
}

func testCluster(t *testing.T, c Config) *manager {
	t.Helper()
	if err := c.prepare(); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	m := newManager(c, exe)
	t.Cleanup(func() {
		if m.ctx.Err() == nil {
			m.shutdown()
		}
	})
	for _, id := range ids {
		if e := m.start(id); e != nil {
			t.Fatal(e)
		}
	}
	go m.observe()
	if !m.until(12*time.Second, func(v View) bool { return v.Leader != "" && v.Available == 3 }) {
		t.Fatal("no majority leader", m.current().Nodes)
	}
	return m
}

func TestCluster(t *testing.T) {
	c := Config{Data: t.TempDir(), Port: testPort(t), Limit: 256, Threshold: 8192}
	m := testCluster(t, c)
	initial := Command{Op: "put", ID: "one", Key: "durable", Value: "committed"}
	x := m.execute(initial)
	if x.Code != "ok" || x.Revision != 1 || !m.converged() {
		t.Fatal(x)
	}
	leader := m.current().Leader
	m.stop(leader, true)
	if !m.until(10*time.Second, func(v View) bool { return v.Leader != "" && v.Leader != leader }) {
		t.Fatal("no new leader")
	}
	if y := m.execute(initial); y.Code != "ok" || y.Revision != 1 {
		t.Fatal(y)
	}
	update := Command{Op: "cas", Key: "durable", Expected: 1, ID: "two", Value: "changed"}
	var a, b Result
	var wg sync.WaitGroup
	wg.Go(func() { a = m.execute(update) })
	wg.Go(func() { u := update; u.ID = "other"; b = m.execute(u) })
	wg.Wait()
	if a.Code == "revision_conflict" {
		a, b = b, a
	}
	if a.Revision != 2 || a.Code != "ok" || b.Code != "revision_conflict" {
		t.Fatal(a, b)
	}
	for i := range 76 {
		k := fmt.Sprint(i)
		if r := m.execute(Command{Op: "put", Key: k, ID: k}); r.Code != "ok" {
			t.Fatal(i, r)
		}
	}
	// Compact beyond the down voter's log, forcing an InstallSnapshot transfer.
	for _, id := range ids {
		if id == leader {
			continue
		}
		var s Status
		if !m.until(6*time.Second, func(v View) bool { return m.call(id, "/status", nil, &s) == nil && s.Revision == 78 }) {
			t.Fatal(s)
		}
		if m.call(id, "/snapshot", true, &s) != nil || s.First <= 2 {
			t.Fatal("compaction", s)
		}
	}
	if m.start(leader) != nil || !m.converged() {
		t.Fatal("snapshot catch-up")
	}
	var recovered Status
	if m.call(leader, "/status", nil, &recovered) != nil || recovered.Restores == 0 {
		t.Fatal("no snapshot transfer", recovered)
	}
	if r := m.experiment("snapshot"); !r.Passed || r.FirstLog <= 1 || r.RestoreMS <= 0 {
		t.Fatal(r)
	}
	if r := m.experiment("quorum"); !r.Passed {
		t.Fatal(r)
	}
	m.shutdown()
	m = testCluster(t, c)
	get := Command{Op: "get", Key: "durable"}
	if !m.until(8*time.Second, func(v View) bool {
		row := m.execute(get).Record
		return row != nil && row.Revision == 2 && row.Value == "changed"
	}) || !m.converged() {
		t.Fatal("restart")
	}
	if res := m.execute(initial); res.Code != "ok" || res.Revision != 1 {
		t.Fatal("lost receipt", res)
	}
	for _, n := range m.current().Nodes {
		if n.Restores == 0 {
			t.Fatal("no disk restore", n)
		}
	}
}

func TestPartitionAndFollowerLoss(t *testing.T) {
	m := testCluster(t, Config{Data: t.TempDir(), Port: testPort(t), Limit: 256, Threshold: 128})
	old := m.current().Leader
	if err := m.action("isolate", old); err != nil {
		t.Fatal(err)
	}
	var out Result
	c := Command{Op: "put", ID: "minority", Key: "unconfirmed"}
	if e := m.call(old, "/apply", c, &out); e != nil || out.Code != "ambiguous" && out.Code != "not_leader" {
		t.Fatal("isolated leader", e, out)
	}
	if !m.until(8*time.Second, func(v View) bool { return v.Leader != "" && v.Leader != old && v.Available == 2 }) {
		t.Fatal("partition election")
	}
	c = Command{Op: "put", ID: "majority", Key: "majority"}
	if res := m.execute(c); res.Code != "ok" {
		t.Fatal(res)
	}
	if m.action("heal", old) != nil || !m.converged() {
		t.Fatal("healing")
	}
	m.stop(old, true)
	c.ID = "follower-down"
	if res := m.execute(c); res.Code != "ok" {
		t.Fatal(res)
	}
	if m.start(old) != nil || !m.converged() {
		t.Fatal("rejoin")
	}
}

func TestInvalidRequests(t *testing.T) {
	m := newManager(Config{}, "")
	defer m.shutdown()
	for _, req := range []struct{ method, path, body string }{
		{"PUT", "/api/kv/key", "{}"}, {"PATCH", "/api/kv/key", `{"value":"s"}`}, {"PUT", "/api/kv/key", strings.Repeat("x", 20000)}, {"POST", "/api/control/stop/Z", ""},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(context.Background(), req.method, req.path, strings.NewReader(req.body))
		r.Header.Set("Idempotency-Key", "id")
		m.handler().ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatal(req.path, w.Code)
		}
	}
}

func TestWorkspaceGuard(t *testing.T) {
	c := Config{Data: t.TempDir(), Port: testPort(t), Limit: 256, Threshold: 128}
	if err := c.prepare(); err != nil {
		t.Fatal(err)
	}
	changed := c
	changed.Limit++
	if changed.prepare() == nil {
		t.Fatal("accepted inconsistent state machine limits")
	}
	if err := os.Remove(filepath.Join(c.Data, "cluster.json")); err != nil {
		t.Fatal(err)
	}
	if c.prepare() == nil {
		t.Fatal("reinitialized existing cluster")
	}
}
