// Package duel owns the rules for a two-seat authoritative match. Step has
// no goroutines, I/O or wall clock. Recorded monotonic times drive leases;
// movement always advances by the same fixed simulation delta.
package duel

import (
	"fmt"
	"math"

	"github.com/Anthonyz5527083/game-server/internal/sim"
)

const (
	Schema   = "orbit.duel/2"
	Rules    = "pickup.1"
	Hz       = 20
	Ready    = 20
	Total    = Ready + 30*Hz
	StopMS   = 500
	LeaseMS  = 10000
	Radius   = 1.12
	MaxBatch = 64
)

type Point [2]float64

var targets = []Point{{54, 51.7}, {62, 58}, {52, 60}, {57, 46}, {65, 53}, {55, 57}, {51, 48}, {63, 45}, {60, 60}, {53, 53}}

type Input struct {
	At    int64
	Seat  int
	Seq   uint32
	X, Y  float64
	Leave bool `json:",omitempty"`
}

type Frame struct {
	Tick         int
	MS           int64
	Inputs       []Input
	Decisions    []string
	Pos          [2]Point
	Ack          [2]uint32
	Age          [2]int64
	Mode         [2]string
	Target, Next Point
	Score        [2]int
	Hit          int
	End          string
	Winner       int
}

type Record struct {
	Schema, Rules, ID, Source string
	Frames                    []Frame
}

type player struct {
	seq     uint32
	last    int64
	stopped bool
}

type Game struct {
	w       sim.World
	p       [2]player
	target  int
	stop    int64
	current Frame
}

func New(stop int64) *Game {
	g := &Game{stop: stop}
	g.w.Add(1)
	g.w.Add(2)
	g.current.Next = targets[0]
	g.current.Pos = positions(&g.w)
	return g
}

func positions(w *sim.World) (out [2]Point) {
	for i, p := range w.Players() {
		out[i] = Point{float64(float32(p.Pos.X)), float64(float32(p.Pos.Y))}
	}
	return
}

func (g *Game) Current() Frame   { return g.current }
func (g *Game) Seq(i int) uint32 { return g.p[i].seq }
func (g *Game) Step(ms int64, batch []Input) (Frame, error) {
	old := g.current
	f := Frame{Tick: old.Tick + 1, Target: old.Next, Next: old.Next, MS: ms, Score: old.Score}
	if old.End != "" || ms <= old.MS || ms > 3600000 || len(batch) > MaxBatch {
		return f, fmt.Errorf("invalid tick, end or batch")
	}
	last := old.MS
	for _, v := range batch {
		if v.At < last || v.At > ms || v.Seat < 1 || v.Seat > 2 || math.IsNaN(v.X) || math.IsNaN(v.Y) || math.Abs(v.X) > 1 || math.Abs(v.Y) > 1 {
			return f, fmt.Errorf("invalid input")
		}
		last = v.At
	}
	if len(batch) > 0 {
		f.Inputs = append([]Input(nil), batch...)
		f.Decisions = make([]string, len(batch))
	}
	chosen := [2]int{-1, -1}
	left := 0
	for n, v := range batch {
		i := v.Seat - 1
		seat := &g.p[i]
		switch {
		case left > 0:
			f.Decisions[n] = "ended"
		case v.At-seat.last >= LeaseMS:
			f.Decisions[n] = "expired"
		case v.Leave:
			left = v.Seat
			f.Decisions[n] = "leave"
		case v.Seq <= seat.seq:
			f.Decisions[n] = "stale"
		default:
			seat.seq = v.Seq
			seat.last = v.At
			if f.Tick <= Ready {
				f.Decisions[n] = "ready"
				continue
			}
			if chosen[i] >= 0 {
				f.Decisions[chosen[i]] = "replaced"
			}
			chosen[i] = n
			f.Decisions[n] = "applied"
		}
	}
	expired := 0
	for i := range g.p {
		p := &g.p[i]
		f.Age[i] = ms - p.last
		if f.Age[i] >= LeaseMS {
			expired |= 1 << i
		}
		id := uint64(i + 1)
		switch {
		case f.Tick <= Ready:
			f.Mode[i] = "ready"
		case f.Age[i] >= g.stop:
			f.Mode[i] = "idle"
			if !p.stopped || chosen[i] >= 0 {
				if chosen[i] >= 0 {
					f.Decisions[chosen[i]] = "timeout-stop"
				}
				f.Mode[i] = "stop"
				p.stopped = true
				g.w.SetInput(id, sim.Input{Seq: p.seq})
			}
		case chosen[i] >= 0:
			if p.stopped {
				f.Mode[i] = "resume"
			} else {
				f.Mode[i] = "apply"
			}
			p.stopped = false
			v := batch[chosen[i]]
			g.w.SetInput(id, sim.Input{Seq: v.Seq, Dir: sim.Vec{X: v.X, Y: v.Y}})
		default:
			f.Mode[i] = "hold"
		}
	}
	g.w.Advance(1.0 / Hz)
	f.Pos = positions(&g.w)
	for i, p := range g.w.Players() {
		f.Ack[i] = p.LastSeq
	}
	switch {
	case expired > 0:
		f.End = "disconnect"
		if expired != 3 {
			f.Winner = 3 - expired
		}
	case left != 0:
		f.End = "leave"
		f.Winner = 3 - left
	case f.Tick > Ready:
		for i, p := range f.Pos {
			if math.Hypot(p[0]-f.Target[0], p[1]-f.Target[1]) <= Radius {
				f.Hit |= 1 << i
				f.Score[i]++
			}
		}
		if max(f.Score[0], f.Score[1]) >= 5 || f.Tick == Total {
			f.End = "goal"
			if f.Tick == Total {
				f.End = "time"
			}
			if f.Score[0] > f.Score[1] {
				f.Winner = 1
			} else if f.Score[0] < f.Score[1] {
				f.Winner = 2
			}
		} else if f.Hit > 0 {
			g.target = (g.target + 1) % len(targets)
			f.Next = targets[g.target]
		}
	}
	g.current = f
	return f, nil
}

func Chase(f Frame, seat int, seq uint32, at int64, speed float64) Input {
	pos := f.Pos[seat-1]
	dx, dy := f.Next[0]-pos[0], f.Next[1]-pos[1]
	d := math.Max(1, math.Hypot(dx, dy))
	return Input{At: at, Seat: seat, Seq: seq, X: dx * speed / d, Y: dy * speed / d}
}

// Scenario uses virtual time, including a repeat of an old sequence number
// during silence. The stale message must not extend the player's lease.
func Scenario() Record {
	g := New(StopMS)
	r := Record{Schema, Rules, "DEMO-41", "scenario", nil}
	for t := 1; t <= Total; t++ {
		at := int64(t * 50)
		f := g.Current()
		var in []Input
		if t <= 31 || t >= 78 {
			in = append(in, Chase(f, 1, uint32(t), at, 1))
		} else if t == 38 {
			in = append(in, Input{At: at, Seat: 1, Seq: 29, X: 1})
		}
		if t == 25 {
			in = append(in, Chase(f, 2, 24, at, 1))
		}
		in = append(in, Chase(f, 2, uint32(t), at, .68))
		out, err := g.Step(at, in)
		if err != nil {
			panic(err)
		}
		r.Frames = append(r.Frames, out)
		if out.End != "" {
			break
		}
	}
	return r
}
