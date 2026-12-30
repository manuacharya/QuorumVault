package main

import (
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/raft"
)

func apply(m *Machine, c Command) Result { return m.Apply(&raft.Log{Data: encode(c)}).(Result) }
func TestMachine(t *testing.T) {
	first := Command{Op: "put", ID: "a", Key: "k", Value: "v"}
	updated := Command{Op: "cas", ID: "b", Key: "k", Value: "new", Expected: 1}
	conflict := Command{Op: "cas", ID: "c", Key: "k", Expected: 1}
	second := Command{Op: "put", ID: "d", Key: "k2"}
	del := Command{Op: "delete", ID: "e", Key: "k"}
	a, b := newMachine(1), newMachine(1)
	for i, step := range []struct {
		cmd  Command
		code string
		rev  uint64
	}{
		{first, "ok", 1}, {updated, "ok", 2}, {first, "ok", 1}, {conflict, "revision_conflict", 2},
		{Command{Op: "delete", ID: "a", Key: "k"}, "id_conflict", 0},
		{second, "dataset_full", 0}, {del, "ok", 3}, {del, "ok", 3}, {second, "dataset_full", 0},
		{Command{Op: "get", Key: "k"}, "missing", 0}, {conflict, "revision_conflict", 2},
		{Command{Op: "delete", ID: "f", Key: "k"}, "missing", 0},
		{Command{Op: "put", ID: "g", Key: "k", Value: "after"}, "ok", 4},
		{Command{Op: "outcome", ID: "b"}, "ok", 2},
	} {
		x, y := apply(a, step.cmd), apply(b, step.cmd)
		if x.Code != step.code || x.Revision != step.rev || !reflect.DeepEqual(x, y) || a.digest() != b.digest() {
			t.Fatalf("step %d: %+v / %+v", i, x, y)
		}
	}
	if r := apply(a, Command{Op: "get", Key: "k"}).Record; r == nil || r.Value != "after" || r.Revision != 4 {
		t.Fatal(r)
	}
}
func TestValidation(t *testing.T) {
	for _, c := range []Command{{}, {Op: "bad"}, {Op: "put", Key: "k"}, {Op: "cas", ID: "i", Key: "k"}, {Op: "delete", ID: "a", Key: "k", Value: "bad"}, {Op: "put", ID: "id", Key: "k", Value: strings.Repeat("a", 2049)}, {Op: "get", Key: "../"}, {Op: "get", Key: strings.Repeat("b", 97)}} {
		if apply(newMachine(2), c).Code != "invalid" {
			t.Fatal(c)
		}
	}
}
func TestSnapshotAtomic(t *testing.T) {
	a := newMachine(2)
	c := Command{Op: "put", Key: "first", ID: "id", Value: "saved"}
	apply(a, c)
	hash := a.digest()
	snap, _ := a.Snapshot()
	apply(a, Command{Op: "delete", Key: "first", ID: "d"})
	restore := func(b []byte) error { return a.Restore(io.NopCloser(bytes.NewReader(b))) }
	if restore(snap.(snapshot)) != nil || a.digest() != hash || apply(a, c).Revision != 1 {
		t.Fatal("snapshot did not restore receipts and state")
	}
	bad := newMachine(2)
	bad.state.Revision = 1
	invalid, _ := bad.Snapshot()
	for _, b := range [][]byte{nil, snap.(snapshot)[:36], invalid.(snapshot)} {
		if restore(b) == nil || a.digest() != hash {
			t.Fatal("partial restore")
		}
	}
}
