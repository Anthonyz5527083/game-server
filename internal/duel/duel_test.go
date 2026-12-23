package duel

import (
	"errors"
	"math"
	"math/rand/v2"
	"reflect"
	"testing"
)

func TestScenarioRuling(t *testing.T) {
	r := Scenario()
	a, e := Analyze(r, 550)
	if e != nil {
		t.Fatal(e)
	}
	if a.Changed != 41 || a.Decision != 41 || len(a.Alternate) != 41 || a.Alternate[40].Hit != 1 || r.Frames[40].Hit != 0 {
		t.Fatal("unexpected counterfactual")
	}
	if len(r.Frames) != 289 || r.Frames[49].Hit != 2 || r.Frames[77].Mode[0] != "resume" || r.Frames[288].Score != [2]int{5, 2} || a.Stops != 1 || a.Resumes != 1 {
		t.Fatal("scenario changed")
	}
	if r.Frames[37].Decisions[0] != "stale" || r.Frames[40].Age[0] != 500 || r.Frames[40].Ack[0] != 31 {
		t.Fatal("stale packet refreshed lease")
	}
	if r.Frames[39].Pos[0] != r.Frames[40].Pos[0] {
		t.Fatal("one extra step after stop")
	}
	b, e := Analyze(r, 500)
	if e != nil || b.Changed != 0 || b.Decision != 0 || !reflect.DeepEqual(b.Alternate, r.Frames) {
		t.Fatal("identity replay differed")
	}
}

func TestFirstDivergentField(t *testing.T) {
	for _, tc := range []struct {
		field string
		edit  func(*Frame)
	}{
		{"Tick", func(f *Frame) { f.Tick++ }},
		{"P1.Pos", func(f *Frame) { f.Pos[0][0] += .01 }},
		{"P2.Ack", func(f *Frame) { f.Ack[1]++ }},
		{"P1.Mode", func(f *Frame) { f.Mode[0] = "resume" }},
		{"P1.Age", func(f *Frame) { f.Age[0]++ }},
		{"Target", func(f *Frame) { f.Target[0] -= .05 }},
		{"Next", func(f *Frame) { f.Next[0] -= .05 }},
		{"Score", func(f *Frame) { f.Score[0]++ }},
		{"Hit", func(f *Frame) { f.Hit = 3 }},
		{"Decisions", func(f *Frame) { f.Decisions[0] = "replaced" }},
		{"End", func(f *Frame) { f.End = "time" }},
		{"Winner", func(f *Frame) { f.Winner = 2 }},
	} {
		t.Run(tc.field, func(t *testing.T) {
			r := Scenario()
			tc.edit(&r.Frames[40])
			r.Frames[44].Score[0] = 5
			var d *Diff
			if !errors.As(Verify(r), &d) || d.Tick != 41 || d.Field != tc.field {
				t.Fatalf("%+v", d)
			}
		})
	}
}

func TestStopLeaseAndReplay(t *testing.T) {
	g := New(StopMS)
	for i := 1; i <= 20; i++ {
		g.Step(int64(i*50), nil)
	}
	one, _ := g.Step(1050, []Input{{At: 1030, Seat: 1, Seq: 1, X: 1}, {At: 1040, Seat: 1, Seq: 2, Y: 1}, {At: 1050, Seat: 1, Seq: 1, X: -1}})
	if one.Ack[0] != 2 || one.Pos[0] != (Point{60, 50.25}) || one.Decisions[0] != "replaced" || one.Decisions[2] != "stale" {
		t.Fatal(one)
	}
	two, _ := g.Step(1539, nil)
	three, _ := g.Step(1540, nil)
	if two.Pos[0] != (Point{60, 50.50}) || three.Pos[0] != two.Pos[0] || three.Mode[0] != "stop" {
		t.Fatal(two, three)
	}
	f, _ := g.Step(9999, []Input{{At: 9999, Seat: 2, Seq: 40}})
	if f.End != "" {
		t.Fatal("early disconnect")
	}
	f, _ = g.Step(11040, []Input{{At: 11040, Seat: 1, Seq: 3}})
	if f.Decisions[0] != "expired" || f.End != "disconnect" || f.Winner != 2 {
		t.Fatal(f)
	}
	if _, e := g.Step(11100, nil); e == nil {
		t.Fatal("second settlement")
	}
}

func TestTimeoutTieAndDualLoss(t *testing.T) {
	g := New(StopMS)
	for i := 1; i <= Total; i++ {
		at := int64(i * 50)
		f, e := g.Step(at, []Input{{At: at, Seq: uint32(i), Seat: 1}, {At: at, Seq: uint32(i), Seat: 2}})
		if e != nil || f.Winner != 0 || (f.End == "time") != (i == Total) {
			t.Fatal(i, e)
		}
	}
	f, _ := New(StopMS).Step(10000, nil)
	if f.End != "disconnect" || f.Winner != 0 {
		t.Fatal(f)
	}
}

func TestSimultaneousHitAndLeave(t *testing.T) {
	g := New(StopMS)
	for i := 1; i <= 20; i++ {
		g.Step(int64(i*50), nil)
	}
	for i := 0; i < 2; i++ {
		g.w.Players()[i].Pos.X = targets[0][0]
		g.w.Players()[i].Pos.Y = targets[0][1]
	}
	f, _ := g.Step(1050, nil)
	if f.Hit != 3 || f.Score != [2]int{1, 1} || f.Next != targets[1] {
		t.Fatal(f)
	}
	f, _ = g.Step(1100, []Input{{At: 1090, Seat: 2, Leave: true}})
	if f.End != "leave" || f.Winner != 1 {
		t.Fatal(f)
	}
}

func TestBadRecords(t *testing.T) {
	for _, tc := range []func(*Record){
		func(r *Record) { r.Schema = "other" }, func(r *Record) { r.Rules = "x" }, func(r *Record) { r.Frames = r.Frames[:50] }, func(r *Record) { r.Frames[1].Inputs[0].At = 0 }, func(r *Record) { r.Frames[0].Inputs[0].X = math.NaN() }, func(r *Record) { r.Frames[2].MS = 1 }, func(r *Record) { r.Frames[0].Inputs = make([]Input, MaxBatch+1) },
	} {
		r := Scenario()
		tc(&r)
		if Verify(r) == nil {
			t.Fatal("bad record accepted")
		}
	}
}

// Fixed seeds cover irregular tick intervals, silent clients, stale messages,
// and bursts. Independent golden expectations are checked above.
func TestSeededSchedules(t *testing.T) {
	for seed := uint64(0); seed < 128; seed++ {
		rng := rand.New(rand.NewPCG(7, seed))
		g := New(StopMS)
		r := Record{Schema, Rules, "TEST", "duo", nil}
		var ms int64
		for i := 1; i <= Total; i++ {
			ms += int64(20 + rng.IntN(70))
			var batch []Input
			for n := rng.IntN(4); n > 0; n-- {
				batch = append(batch, Input{At: ms, Seat: rng.IntN(2) + 1, Seq: uint32(rng.IntN(i*3) + 1), X: rng.Float64()*2 - 1, Y: rng.Float64()*2 - 1})
			}
			f, e := g.Step(ms, batch)
			if e != nil {
				t.Fatal(seed, e)
			}
			r.Frames = append(r.Frames, f)
			if f.End != "" {
				break
			}
		}
		if err := Verify(r); err != nil {
			t.Fatal(seed, err)
		}
	}
}

func BenchmarkReview(b *testing.B) {
	r := Scenario()
	b.ResetTimer()
	for b.Loop() {
		if e := Verify(r); e != nil {
			b.Fatal(e)
		}
	}
}
