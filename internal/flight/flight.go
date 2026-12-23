// Package flight records the exact order in which a room consumes inputs.
// Caller holds the room lock. Only the writer goroutine performs I/O.
package flight

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Anthonyz5527083/game-server/internal/sim"
)

const Version = "orbit.room/1"
const MaxEvents = 12000
const MaxPlayers = 8
const MaxFiles = 64

type State struct {
	Seat uint32
	ACK  uint32
	X, Y float32
}

type Event struct {
	Op      string
	Seat    uint32  `json:",omitempty"`
	Seq     uint32  `json:",omitempty"`
	X, Y    float64 `json:",omitempty"`
	Tick    uint64  `json:",omitempty"`
	Players []State `json:",omitempty"`
}

type Tape struct {
	Schema     string
	IntervalNS int64
	Events     []Event
	Guard      bool `json:",omitempty"`
}

type Writer struct {
	dir            string
	blocks         chan []Event
	queue          chan *Tape
	wg             sync.WaitGroup
	Dropped, Saved atomic.Uint64
}

type Session struct {
	w    *Writer
	data *Tape
	seat map[uint64]uint32
	next uint32
}

func New(dir string) (*Writer, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	w := &Writer{dir: dir, blocks: make(chan []Event, 16), queue: make(chan *Tape, 8)}
	// Reserve a bounded pool before accepting players. No growing event array
	// or multi-megabyte copy under the room lock at higher tick counts.
	for range cap(w.blocks) {
		w.blocks <- make([]Event, 0, MaxEvents)
	}
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		for t := range w.queue {
			if err := w.save(t); err != nil {
				w.Dropped.Add(1)
				slog.Warn("trace not saved", "error", err)
			} else {
				w.Saved.Add(1)
			}
			w.release(t.Events)
		}
	}()
	return w, nil
}

// Close is called once after the manager and all producers have stopped.
func (w *Writer) Close() {
	close(w.queue)
	w.wg.Wait()
	slog.Info("room trace writer closed", "saved", w.Saved.Load(), "dropped", w.Dropped.Load())
}

func (w *Writer) save(t *Tape) error {
	files, err := os.ReadDir(w.dir)
	if err != nil {
		return err
	}
	count := 0
	for _, f := range files {
		if ok, _ := filepath.Match("room-*.json", f.Name()); ok {
			count++
		}
	}
	if count >= MaxFiles {
		return fmt.Errorf("directory has %d tapes, rotate it", count)
	}
	f, e := os.CreateTemp(w.dir, "room-*.part")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(t)
	if e == nil {
		info, err := f.Stat()
		if err != nil {
			e = err
		} else if info.Size() > 5<<20 {
			e = fmt.Errorf("trace exceeds 5 MiB")
		}
	}
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	// A link publishes the complete file without overwriting a previous tape.
	return os.Link(f.Name(), f.Name()[:len(f.Name())-5]+".json")
}

func (w *Writer) Start(dt time.Duration) *Session {
	if w == nil {
		return nil
	}
	select {
	case block := <-w.blocks:
		return &Session{w: w, data: &Tape{Schema: Version, IntervalNS: int64(dt), Events: block}, seat: make(map[uint64]uint32, MaxPlayers)}
	default:
		w.Dropped.Add(1)
		return nil
	}
}

func (w *Writer) release(events []Event) {
	clear(events)
	// Each session owns exactly one borrowed block. Returning it must never
	// wait on the disk writer or another room.
	select {
	case w.blocks <- events[:0]:
	default:
		panic("flight: duplicate return")
	}
}

func (s *Session) drop() { s.w.Dropped.Add(1); s.w.release(s.data.Events); s.data = nil; s.seat = nil }
func (s *Session) append(e Event) {
	if len(s.data.Events) >= MaxEvents {
		s.drop()
		return
	}
	s.data.Events = append(s.data.Events, e)
}

// Newer compares sequence numbers modulo 2^32. The exact half range is ambiguous.
func Newer(seq, prev uint32) bool { delta := seq - prev; return delta != 0 && delta < 1<<31 }
func (s *Session) SetGuard(g bool) {
	if s != nil && s.data != nil {
		s.data.Guard = g
	}
}

func (s *Session) Join(id uint64) {
	if s == nil || s.data == nil {
		return
	}
	if len(s.seat) >= MaxPlayers {
		s.drop()
		return
	}
	s.next++
	s.seat[id] = s.next
	s.append(Event{Op: "join", Seat: s.next})
}

func (s *Session) Leave(id uint64) {
	if s == nil || s.data == nil {
		return
	}
	n := s.seat[id]
	delete(s.seat, id)
	s.append(Event{Op: "leave", Seat: n})
}

func (s *Session) Move(id uint64, v sim.Input) {
	if s == nil || s.data == nil {
		return
	}
	x, y := v.Dir.X, v.Dir.Y
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		x, y = 0, 0
	}
	s.append(Event{Op: "move", Seat: s.seat[id], Seq: v.Seq, X: x, Y: y})
}

func (s *Session) Step(w *sim.World) {
	if s == nil || s.data == nil {
		return
	}
	players := make([]State, len(w.Players()))
	for i, p := range w.Players() {
		players[i] = State{s.seat[p.ID], p.LastSeq, float32(p.Pos.X), float32(p.Pos.Y)}
	}
	s.append(Event{Op: "step", Tick: w.Tick(), Players: players})
}

func (s *Session) Finish() {
	if s == nil || s.data == nil {
		return
	}
	if len(s.seat) != 0 {
		s.drop()
		return
	}
	select {
	case s.w.queue <- s.data:
		s.data = nil
		s.seat = nil
	default:
		s.drop()
	}
}

// Verify reconstructs membership and movement from scratch. IDs in the
// recording are local join ordinals, never account IDs or session tokens.
type Stats struct {
	Ticks                                    uint64
	Moves, Replaced, Joins                   int
	Ignored                                  int
	FirstChange                              uint64
	ChangedSeat, RecordedACK, AlternativeACK uint32
	RecordedPos, AlternativePos              [2]float32
	RejectedEvents                           []int `json:",omitempty"`
}

func Verify(t Tape) (Stats, error) {
	var r Stats
	if t.Schema != Version || t.IntervalNS <= 0 || t.IntervalNS > int64(time.Second) || len(t.Events) < 2 || len(t.Events) > MaxEvents {
		return r, fmt.Errorf("invalid room trace header")
	}
	var world, alternate sim.World
	last, other := map[uint32]uint32{}, map[uint32]uint32{}
	accepted := func(seq, seat uint32, m map[uint32]uint32, guard bool) bool {
		if old, ok := m[seat]; ok && guard && !Newer(seq, old) {
			return false
		}
		m[seat] = seq
		return true
	}
	active := map[uint32]bool{}
	pending := map[uint32]bool{}
	for i, e := range t.Events {
		bad := func(field string) error { return fmt.Errorf("event %d tick %d: %s", i+1, r.Ticks+1, field) }
		if e.Op != "step" && (len(e.Players) > 0 || e.Tick != 0) {
			return r, bad("unexpected state")
		}
		if e.Op != "move" && (e.X != 0 || e.Y != 0 || e.Seq != 0) {
			return r, bad("unexpected movement")
		}
		id := uint64(e.Seat)
		switch e.Op {
		case "join":
			if len(active) >= MaxPlayers || e.Seat != uint32(r.Joins+1) {
				return r, bad("join")
			}
			r.Joins++
			active[e.Seat] = true
			world.Add(id)
			alternate.Add(id)
		case "leave":
			if !active[e.Seat] {
				return r, bad("leave")
			}
			delete(active, e.Seat)
			delete(pending, e.Seat)
			world.Remove(id)
			alternate.Remove(id)
			if len(active) == 0 && i != len(t.Events)-1 {
				return r, bad("room already closed")
			}
		case "move":
			if !active[e.Seat] {
				return r, bad("unknown seat")
			}
			v := sim.Input{Seq: e.Seq, Dir: sim.Vec{X: e.X, Y: e.Y}}
			if accepted(e.Seq, e.Seat, other, !t.Guard) {
				alternate.SetInput(id, v)
			}
			if !accepted(e.Seq, e.Seat, last, t.Guard) {
				r.Ignored++
				r.RejectedEvents = append(r.RejectedEvents, i)
				continue
			}
			if !world.SetInput(id, v) {
				return r, bad("input")
			}
			if pending[e.Seat] {
				r.Replaced++
			}
			pending[e.Seat] = true
			r.Moves++
		case "step":
			if e.Seat != 0 || e.Tick != r.Ticks+1 || len(e.Players) != len(active) || len(active) == 0 {
				return r, bad("membership or tick")
			}
			world.Advance(time.Duration(t.IntervalNS).Seconds())
			alternate.Advance(time.Duration(t.IntervalNS).Seconds())
			clear(pending)
			for j, p := range world.Players() {
				have := e.Players[j]
				want := State{uint32(p.ID), p.LastSeq, float32(p.Pos.X), float32(p.Pos.Y)}
				p2 := alternate.Players()[j]
				if r.FirstChange == 0 && (want.ACK != p2.LastSeq || want.X != float32(p2.Pos.X) || want.Y != float32(p2.Pos.Y)) {
					r.FirstChange = e.Tick
					r.ChangedSeat = want.Seat
					r.RecordedACK = want.ACK
					r.AlternativeACK = p2.LastSeq
					r.RecordedPos = [2]float32{want.X, want.Y}
					r.AlternativePos = [2]float32{float32(p2.Pos.X), float32(p2.Pos.Y)}
				}
				if have != want {
					return r, bad(fmt.Sprintf("seat %d expected %+v recorded %+v", p.ID, want, have))
				}
			}
			r.Ticks++
		default:
			return r, bad("unknown event")
		}
	}
	if len(active) != 0 || r.Joins == 0 {
		return r, fmt.Errorf("incomplete room")
	}
	return r, nil
}
