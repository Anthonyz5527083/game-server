// Command orbit starts the loopback playtest desk or checks saved matches in CI.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/Anthonyz5527083/game-server/internal/duel"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
func run(args []string, out, errout io.Writer) int {
	fail := func(code int, e any) int { fmt.Fprintln(errout, e); return code }
	if len(args) == 0 || args[0] == "serve" {
		exe, e := os.Executable()
		if e != nil {
			return fail(2, e)
		}
		dir := filepath.Join(filepath.Dir(exe), "cases")
		if len(args) == 2 {
			dir = args[1]
		} else if len(args) > 2 {
			return fail(2, "serve [dir]")
		}
		h, e := initialize(dir)
		if e != nil {
			return fail(2, e)
		}
		fmt.Fprintf(out, "Orbit   http://%s/   Ctrl+C to stop\nCases   %s\n", host, dir)
		s := http.Server{Addr: host, Handler: h, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
		return fail(2, s.ListenAndServe())
	}
	if args[0] == "demo" && len(args) == 2 {
		b, _ := json.Marshal(duel.Scenario())
		if e := writeOnce(args[1], b); e != nil {
			return fail(2, e)
		}
		return 0
	}
	if len(args) < 2 || !(args[0] == "verify" && len(args) == 2 || args[0] == "report" && len(args) == 3 || args[0] == "compare" && len(args) == 3) {
		return fail(2, "orbit serve [archive-dir] | demo out.json | verify in.json | compare in.json delay-ms | report in.json out.html")
	}
	f, e := os.Open(args[1])
	if e != nil {
		return fail(2, e)
	}
	defer f.Close()
	raw, e := read(f)
	if e != nil {
		return fail(2, e)
	}
	delay := int64(550)
	if args[0] == "compare" {
		delay, e = strconv.ParseInt(args[2], 10, 64)
		if e != nil || delay < 50 || delay > 2000 {
			return fail(2, "50..2000 ms")
		}
	}
	p, e := analyze(raw, delay)
	if e != nil {
		return fail(1, e)
	}
	if args[0] == "report" {
		b, e := page(p, false)
		if e != nil {
			return fail(2, e)
		}
		if e = writeOnce(args[2], b); e != nil {
			return fail(2, e)
		}
	}
	if p.Room != nil {
		if args[0] == "compare" {
			return fail(2, "only duel traces have stop policies")
		}
		json.NewEncoder(out).Encode(p.Stats)
		return 0
	}
	a := p.Duel
	last := a.Record.Frames[len(a.Record.Frames)-1]
	v := map[string]any{"id": a.Record.ID, "ticks": last.Tick, "score": last.Score, "winner": last.Winner, "reason": last.End, "verified": true, "stops": a.Stops, "resumes": a.Resumes, "stale": a.Stale, "replaced": a.Replaced}
	if args[0] == "compare" {
		v["delayMS"] = delay
		v["firstChange"] = a.Changed
		v["firstRuling"] = a.Decision
		if a.Decision > 0 {
			v["actualScore"] = a.Record.Frames[a.Decision-1].Score
			v["alternateScore"] = a.Alternate[a.Decision-1].Score
		}
	}
	json.NewEncoder(out).Encode(v)
	if args[0] == "compare" && a.Decision != 0 {
		return 3
	}
	return 0
}
