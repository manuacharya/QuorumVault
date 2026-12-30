package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"unicode/utf8"
)

//go:embed web/*
var assets embed.FS

func respond(w http.ResponseWriter, out Result) {
	status := map[string]int{"ok": 200, "invalid": 400, "missing": 404, "unknown_id": 404, "id_conflict": 409, "revision_conflict": 409, "dataset_full": 507, "history_full": 507, "not_leader": 503, "unavailable": 503, "ambiguous": 504}[out.Code]
	if status == 0 {
		status = 500
	}
	send(w, status, out)
}

func (m *manager) records(w http.ResponseWriter, r *http.Request) {
	c := Command{Key: r.PathValue("key"), ID: r.Header.Get("Idempotency-Key")}
	switch r.Method {
	case "GET":
		if r.PathValue("id") != "" {
			c = Command{Op: "outcome", ID: r.PathValue("id")}
		} else if c.Key == "" {
			c = Command{Op: "list", After: r.URL.Query().Get("after")}
		} else {
			c.Op = "get"
			c.ID = ""
		}
	case "DELETE":
		c.Op = "delete"
	case "PUT", "PATCH":
		var body struct {
			Value    *string `json:"value"`
			Expected uint64  `json:"expected"`
		}
		data, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		if e != nil || !utf8.Valid(data) || d.Decode(&body) != nil || d.Decode(new(any)) != io.EOF || body.Value == nil {
			respond(w, Result{Code: "invalid"})
			return
		}
		c.Value = *body.Value
		c.Expected = body.Expected
		c.Op = "put"
		if r.Method == "PATCH" {
			c.Op = "cas"
		}
	}
	respond(w, m.execute(c))
}

func (m *manager) action(action, id string) error {
	if !slices.Contains(ids, id) {
		return errAction
	}
	var n Status
	switch action {
	case "stop":
		m.stop(id, true)
	case "restore":
		if err := m.start(id); err != nil {
			return err
		}
		if m.current().Nodes[int(id[0]-'A')].Isolated {
			return m.action("heal", id)
		}
	case "isolate", "heal", "snapshot":
		if err := m.call(id, "/"+action, true, &n); err != nil {
			return err
		}
		m.record("Control", id, action+" completed")
	default:
		return errAction
	}
	return nil
}

func (m *manager) handler() http.Handler {
	mux := http.NewServeMux()
	root, _ := fs.Sub(assets, "web")
	mux.Handle("GET /", http.FileServerFS(root))
	for _, route := range []string{"GET /api/kv", "GET /api/kv/{key}", "PUT /api/kv/{key}", "PATCH /api/kv/{key}", "DELETE /api/kv/{key}", "GET /api/operations/{id}"} {
		mux.HandleFunc(route, m.records)
	}
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) { send(w, 200, m.current()) })
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		v := m.current()
		code := 503
		if v.Leader != "" {
			code = 200
		}
		send(w, code, map[string]any{"leader": v.Leader, "available": v.Available, "quorum": v.Quorum})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		v := m.current()
		metrics(w, v.Nodes[:])
		for k, n := range map[string]any{"available": v.Available, "quorum": bit(v.Quorum), "writes_total": v.Writes, "reads_total": v.Reads, "rejected_total": v.Rejected, "ambiguous_total": v.Ambiguous, "leaderships_total": v.Changes, "recoveries_total": v.Recoveries, "throughput": v.Rate} {
			fmt.Fprintf(w, "quorumvault_cluster_%s %v\n", k, n)
		}
	})
	mux.HandleFunc("POST /api/control/{action}/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !m.controls.TryLock() {
			send(w, 409, Result{Code: "busy"})
			return
		}
		defer m.controls.Unlock()
		action, id := r.PathValue("action"), r.PathValue("id")
		v := m.current()
		if v.Running != "" && v.Running != "traffic" {
			send(w, 409, Result{Code: "busy"})
			return
		}
		var err error
		switch {
		case action == "reset" && id == "all":
			for _, node := range ids {
				if err = m.action("restore", node); err != nil {
					break
				}
			}
		case action == "minority" && id == "all" && v.Leader != "":
			for _, node := range ids {
				if node != v.Leader {
					m.stop(node, true)
				}
			}
		default:
			err = m.action(action, id)
		}
		if err != nil {
			send(w, 400, Result{Code: "control_unavailable"})
			return
		}
		send(w, 200, Result{Code: "ok"})
	})
	mux.HandleFunc("POST /api/runs/{kind}", m.launch)
	mux.HandleFunc("GET /api/reports", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", "attachment; filename=quorumvault.json")
		send(w, 200, m.current().Runs)
	})
	return mux
}

var errAction = errors.New("invalid action")
