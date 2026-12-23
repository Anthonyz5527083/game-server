package duel

import (
	"fmt"
	"regexp"
	"slices"
)

var id = regexp.MustCompile("^[A-Za-z0-9-]{4,32}$")

type Diff struct {
	Tick      int
	Field     string
	Want, Got any
}

func (d *Diff) Error() string {
	return fmt.Sprintf("T%d %s expected %v, recorded %v", d.Tick, d.Field, d.Want, d.Got)
}

func diff(w, f Frame) *Diff {
	bad := func(key string, a, b any) *Diff { return &Diff{w.Tick, key, a, b} }
	if w.Tick != f.Tick {
		return bad("Tick", w.Tick, f.Tick)
	}
	if !slices.Equal(w.Decisions, f.Decisions) {
		return bad("Decisions", w.Decisions, f.Decisions)
	}
	for s := 0; s < 2; s++ {
		field := [2]string{"P1.", "P2."}[s]
		if w.Mode[s] != f.Mode[s] {
			return bad(field+"Mode", w.Mode[s], f.Mode[s])
		}
		if w.Age[s] != f.Age[s] {
			return bad(field+"Age", w.Age[s], f.Age[s])
		}
		if w.Ack[s] != f.Ack[s] {
			return bad(field+"Ack", w.Ack[s], f.Ack[s])
		}
		if w.Pos[s] != f.Pos[s] {
			return bad(field+"Pos", w.Pos[s], f.Pos[s])
		}
	}
	if w.Target != f.Target {
		return bad("Target", w.Target, f.Target)
	}
	if w.Hit != f.Hit {
		return bad("Hit", w.Hit, f.Hit)
	}
	if w.Score != f.Score {
		return bad("Score", w.Score, f.Score)
	}
	if w.Next != f.Next {
		return bad("Next", w.Next, f.Next)
	}
	if w.End != f.End {
		return bad("End", w.End, f.End)
	}
	if w.Winner != f.Winner {
		return bad("Winner", w.Winner, f.Winner)
	}
	return nil
}

// Verify treats inputs and the relative clock as given facts. No recorded
// position, decision, score or outcome is fed into the next replay step.
func Verify(r Record) error {
	if r.Schema != Schema || r.Rules != Rules || !id.MatchString(r.ID) || (r.Source != "scenario" && r.Source != "duo" && r.Source != "bot") || len(r.Frames) == 0 || len(r.Frames) > Total {
		return fmt.Errorf("invalid header, version or frame count")
	}
	g := New(StopMS)
	for i, f := range r.Frames {
		w, err := g.Step(f.MS, f.Inputs)
		if err != nil {
			return fmt.Errorf("T%d %w", i+1, err)
		}
		if d := diff(w, f); d != nil {
			return d
		}
	}
	if g.current.End == "" {
		return fmt.Errorf("T%d missing terminal event", g.current.Tick)
	}
	return nil
}

type Review struct {
	Record                          Record
	DelayMS                         int64
	Changed                         int
	Decision                        int
	Alternate                       []Frame
	Stale, Replaced, Stops, Resumes int
}

// Reuse the actual inputs, including the bot's, in both runs. End at the first
// score difference: further commands may be reacting to different targets.
func Analyze(r Record, delay int64) (Review, error) {
	v := Review{Record: r, DelayMS: delay}
	if delay < 50 || delay > 2000 {
		return v, fmt.Errorf("delay out of range")
	}
	if err := Verify(r); err != nil {
		return v, err
	}
	alt := New(delay)
	for _, f := range r.Frames {
		for _, d := range f.Decisions {
			switch d {
			case "stale":
				v.Stale++
			case "replaced":
				v.Replaced++
			}
		}
		for _, m := range f.Mode {
			switch m {
			case "stop":
				v.Stops++
			case "resume":
				v.Resumes++
			}
		}
		if v.Decision > 0 {
			continue
		}
		a, err := alt.Step(f.MS, f.Inputs)
		if err != nil {
			return v, err
		}
		if v.Changed == 0 && (a.Pos != f.Pos || a.Mode != f.Mode) {
			v.Changed = f.Tick
		}
		if a.Hit != f.Hit || a.End != f.End || a.Winner != f.Winner {
			v.Decision = f.Tick
		}
		v.Alternate = append(v.Alternate, a)
	}
	return v, nil
}
