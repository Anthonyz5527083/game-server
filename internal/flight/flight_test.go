package flight

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Anthonyz5527083/game-server/internal/sim"
)

func TestReplacedAndDivergence(t *testing.T) {
	tape := Tape{Schema: Version, IntervalNS: int64(50 * time.Millisecond), Events: []Event{{Op: "join", Seat: 1}, {Op: "move", Seat: 1, Seq: 1, Y: 1}, {Op: "move", Seat: 1, Seq: 2, X: 1}, {Op: "step", Tick: 1, Players: []State{{1, 2, 60.25, 50}}}, {Op: "leave", Seat: 1}}}
	if st, e := Verify(tape); e != nil || st.Replaced != 1 {
		t.Fatal(st, e)
	}
	tape.Events[3].Players[0].ACK = 1
	if _, e := Verify(tape); e == nil {
		t.Fatal("ACK mismatch accepted")
	}
	if _, e := Verify(Tape{Schema: Version, IntervalNS: 10, Events: tape.Events[:3]}); e == nil {
		t.Fatal("partial sample")
	}
}

func TestLimits(t *testing.T) {
	w, e := New(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	var all []*Session
	for i := 0; i < 17; i++ {
		s := w.Start(time.Millisecond)
		s.Join(7)
		all = append(all, s)
	}
	if all[16] != nil {
		t.Fatal("unbounded recorders")
	}
	for i := 0; i <= MaxEvents; i++ {
		all[0].Move(7, sim.Input{})
	}
	for _, s := range all {
		s.Finish()
	}
	w.Close()
	if w.Dropped.Load() != 17 || w.Saved.Load() != 0 || len(w.blocks) != cap(w.blocks) {
		t.Fatal("lost drop accounting")
	}
}

func TestSerialWrap(t *testing.T) {
	for _, c := range []struct {
		seq, old uint32
		accept   bool
	}{{1, 0, true}, {7, 7, false}, {99, 100, false}, {0, ^uint32(0), true}, {^uint32(0), 0, false}, {1 << 31, 0, false}} {
		if Newer(c.seq, c.old) != c.accept {
			t.Fatal(c)
		}
	}
}

func TestSavedGuardedRecording(t *testing.T) {
	dir := t.TempDir()
	w, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	s := w.Start(50 * time.Millisecond)
	s.SetGuard(true)
	s.Join(10020)
	s.Join(10021)
	var world sim.World
	world.Add(10020)
	world.Add(10021)
	in := sim.Input{Seq: 100, Dir: sim.Vec{X: -1}}
	s.Move(10020, in)
	world.SetInput(10020, in)
	world.Advance(.05)
	s.Step(&world)
	s.Move(10020, sim.Input{Seq: 99, Dir: sim.Vec{X: 1}})
	world.Advance(.05)
	s.Step(&world)
	s.Leave(10021)
	s.Leave(10020)
	s.Finish()
	s.Finish()
	w.Close()
	if w.Dropped.Load() != 0 || w.Saved.Load() != 1 || len(w.blocks) != cap(w.blocks) {
		t.Fatal("expected one complete trace")
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != 1 {
		t.Fatal(files, e)
	}
	b, e := os.ReadFile(filepath.Join(dir, files[0].Name()))
	if e != nil {
		t.Fatal(e)
	}
	var r Tape
	if e = json.Unmarshal(b, &r); e != nil {
		t.Fatal(e)
	}
	st, e := Verify(r)
	if e != nil || st.FirstChange != 2 || st.Ignored != 1 || st.RecordedACK != 100 || st.AlternativeACK != 99 || st.RecordedPos[0] != 59.5 || st.AlternativePos[0] != 60 {
		t.Fatal(st, e)
	}
	r.Guard = false
	if _, e := Verify(r); e == nil {
		t.Fatal("incorrect policy accepted")
	}
}

func TestRotationAndInvalidEvents(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < MaxFiles; i++ {
		if e := os.WriteFile(filepath.Join(dir, fmt.Sprintf("room-%d.json", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	w, e := New(dir)
	if e != nil {
		t.Fatal(e)
	}
	s := w.Start(50 * time.Millisecond)
	s.Join(7)
	s.Leave(7)
	s.Finish()
	w.Close()
	if w.Saved.Load() != 0 || w.Dropped.Load() != 1 {
		t.Fatal("expected limit")
	}
	for _, bad := range []Event{{Op: "join", Seat: 2}, {Op: "leave", Seat: 1}, {Op: "step", Tick: 1}, {Op: "move", Seat: 2}, {Op: "unknown"}, {Op: "join", Seat: 1, X: 3}, {Op: "move", Seat: 1, Tick: 1}} {
		if _, e := Verify(Tape{Schema: Version, IntervalNS: 50000000, Events: []Event{bad, {Op: "leave", Seat: 1}}}); e == nil {
			t.Fatal(bad)
		}
	}
}
