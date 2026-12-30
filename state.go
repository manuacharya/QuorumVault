package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/raft"
)

const maxOperations = 50000

var identifier = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,96}$`)

func validID(s string) bool {
	return s != "." && s != ".." && identifier.MatchString(s)
}

type Command struct {
	Op       string `json:"op"`
	ID       string `json:"id,omitempty"`
	Key      string `json:"key,omitempty"`
	Value    string `json:"value,omitempty"`
	Expected uint64 `json:"expected,omitempty"`
	After    string `json:"after,omitempty"`
}

func (c Command) mutation() bool { return c.Op == "put" || c.Op == "cas" || c.Op == "delete" }

func (c Command) valid() bool {
	if c.Op == "list" {
		return c == (Command{Op: "list", After: c.After}) && (c.After == "" || validID(c.After))
	}
	if c.Op == "outcome" {
		return c == (Command{Op: "outcome", ID: c.ID}) && validID(c.ID)
	}
	if !validID(c.Key) || c.After != "" {
		return false
	}
	if c.Op == "get" {
		return c == (Command{Op: "get", Key: c.Key})
	}
	return c.mutation() && validID(c.ID) && (c.Op == "cas") == (c.Expected > 0) && len(c.Value) <= 2048 && utf8.ValidString(c.Value) && (c.Op != "delete" || c.Value == "")
}

type Record struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Revision uint64 `json:"revision"`
}

type Result struct {
	Code     string   `json:"code"`
	ID       string   `json:"id,omitempty"`
	Revision uint64   `json:"revision,omitempty"`
	Record   *Record  `json:"record,omitempty"`
	Records  []Record `json:"records,omitempty"`
	Next     string   `json:"next,omitempty"`
}

type Receipt struct {
	Fingerprint [32]byte
	Code        string
	Revision    uint64
}

type State struct {
	Format   int
	Limit    int
	Revision uint64
	Records  map[string]Record
	History  map[string]Receipt
}

type Machine struct {
	mu          sync.RWMutex
	state       State
	restored    uint64
	restoreTime time.Duration
}

func newMachine(limit int) *Machine {
	return &Machine{state: State{Format: 1, Limit: limit, Records: make(map[string]Record), History: make(map[string]Receipt)}}
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (m *Machine) Apply(l *raft.Log) any {
	var c Command
	if json.Unmarshal(l.Data, &c) != nil || !c.valid() {
		return Result{Code: "invalid"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &m.state
	row, exists := s.Records[c.Key]
	switch c.Op {
	case "get":
		if !exists {
			return Result{Code: "missing"}
		}
		return Result{Code: "ok", Record: &row}
	case "list":
		keys := make([]string, 0, len(s.Records))
		for k := range s.Records {
			if k > c.After {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		out := Result{Code: "ok"}
		if len(keys) > 50 {
			keys = keys[:50]
			out.Next = keys[49]
		}
		for _, k := range keys {
			out.Records = append(out.Records, s.Records[k])
		}
		return out
	}
	prev, seen := s.History[c.ID]
	if c.Op == "outcome" && !seen {
		return Result{ID: c.ID, Code: "unknown_id"}
	}
	hash := sha256.Sum256(encode(c))
	if seen {
		if c.Op != "outcome" && prev.Fingerprint != hash {
			return Result{Code: "id_conflict", ID: c.ID}
		}
		return Result{ID: c.ID, Code: prev.Code, Revision: prev.Revision}
	}
	// Never evict receipts. Refuse admission before a new ID can change anything.
	if len(s.History) >= maxOperations {
		return Result{ID: c.ID, Code: "history_full"}
	}
	out := Result{ID: c.ID, Code: "ok"}
	switch {
	case c.Op == "cas" && row.Revision != c.Expected:
		out.Code = "revision_conflict"
		out.Revision = row.Revision
	case c.Op == "delete" && !exists:
		out.Code = "missing"
	case !exists && len(s.Records) >= s.Limit:
		out.Code = "dataset_full"
	default:
		s.Revision++
		out.Revision = s.Revision
		if c.Op == "delete" {
			delete(s.Records, c.Key)
		} else {
			s.Records[c.Key] = Record{c.Key, c.Value, s.Revision}
		}
	}
	s.History[c.ID] = Receipt{hash, out.Code, out.Revision}
	return out
}

type snapshot []byte

func (m *Machine) Snapshot() (raft.FSMSnapshot, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b := encode(m.state)
	sum := sha256.Sum256(b)
	return snapshot(append(sum[:], b...)), nil
}

func (s snapshot) Persist(w raft.SnapshotSink) error {
	if _, err := io.Copy(w, bytes.NewReader(s)); err != nil {
		w.Cancel()
		return err
	}
	return w.Close()
}

func (snapshot) Release() {}

func (m *Machine) Restore(r io.ReadCloser) error {
	start := time.Now()
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, 96<<20))
	if err != nil {
		return err
	}
	bad := errors.New("invalid vault snapshot")
	if len(b) < 33 || len(b) >= 96<<20 {
		return bad
	}
	sum := sha256.Sum256(b[32:])
	if !bytes.Equal(sum[:], b[:32]) {
		return bad
	}
	var s State
	if json.Unmarshal(b[32:], &s) != nil {
		return bad
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.Format != 1 || s.Limit != m.state.Limit || s.Records == nil || s.History == nil || len(s.Records) > s.Limit || len(s.History) > maxOperations || s.Revision > uint64(len(s.History)) {
		return bad
	}
	successes := map[uint64]bool{}
	for id, h := range s.History {
		if !validID(id) || h.Revision > s.Revision || h.Fingerprint == [32]byte{} {
			return bad
		}
		switch h.Code {
		case "ok":
			if h.Revision == 0 || successes[h.Revision] {
				return bad
			}
			successes[h.Revision] = true
		case "revision_conflict":
		case "missing", "dataset_full":
			if h.Revision != 0 {
				return bad
			}
		default:
			return bad
		}
	}
	if uint64(len(successes)) != s.Revision {
		return bad
	}
	for k, v := range s.Records {
		if k != v.Key || !validID(k) || len(v.Value) > 2048 || !successes[v.Revision] {
			return bad
		}
		delete(successes, v.Revision)
	}
	m.state = s
	m.restored++
	m.restoreTime = time.Since(start)
	return nil
}

func (m *Machine) digest() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return fmt.Sprintf("%x", sha256.Sum256(encode(m.state)))
}
