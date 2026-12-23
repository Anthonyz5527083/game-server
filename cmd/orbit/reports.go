package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/Anthonyz5527083/game-server/internal/duel"
	"github.com/Anthonyz5527083/game-server/internal/flight"
)

//go:embed desk.html
var desk []byte

//go:embed style.css
var styles []byte

//go:embed app.js
var script []byte

const maxFile = 5 << 20

func read(r io.Reader) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, maxFile+1))
	if len(b) > maxFile {
		return nil, fmt.Errorf("limit 5 MiB")
	}
	return b, e
}

func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	var a, c any
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	want, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if e = json.Unmarshal(want, &c); e != nil {
		return e
	}
	if !reflect.DeepEqual(a, c) {
		return fmt.Errorf("non-canonical fields, missing values or invalid array sizes")
	}
	return nil
}

type report struct {
	Duel  *duel.Review  `json:",omitempty"`
	Room  *flight.Tape  `json:",omitempty"`
	Stats *flight.Stats `json:",omitempty"`
}

func analyze(b []byte, delay int64) (report, error) {
	var tag struct{ Schema string }
	if err := json.Unmarshal(b, &tag); err != nil {
		return report{}, err
	}
	switch tag.Schema {
	case duel.Schema:
		var r duel.Record
		if err := decode(b, &r); err != nil {
			return report{}, err
		}
		a, e := duel.Analyze(r, delay)
		if e != nil {
			return report{}, e
		}
		return report{Duel: &a}, nil
	case flight.Version:
		var r flight.Tape
		if err := decode(b, &r); err != nil {
			return report{}, err
		}
		st, e := flight.Verify(r)
		if e != nil {
			return report{}, e
		}
		return report{Room: &r, Stats: &st}, nil
	}
	return report{}, fmt.Errorf("unknown schema: need orbit.duel/2 or orbit.room/1")
}

func page(p report, local bool) ([]byte, error) {
	b, e := json.Marshal(p)
	if e != nil {
		return nil, e
	}
	// Only the built-in demonstration bundles both TCP samples.
	// Exports of a user's own match contain only that user's recording.
	samples := []byte("null")
	if !local && p.Duel != nil && p.Duel.Record.ID == "DEMO-41" && p.Duel.Record.Source == "scenario" {
		c, e := analyze(compat, 550)
		if e != nil {
			return nil, e
		}
		g, e := analyze(guarded, 550)
		if e != nil {
			return nil, e
		}
		samples, e = json.Marshal([2]report{c, g})
		if e != nil {
			return nil, e
		}
	}
	out := bytes.Replace(desk, []byte("/*CSS*/"), styles, 1)
	out = bytes.Replace(out, []byte("/*SAMPLES*/null"), samples, 1)
	out = bytes.Replace(out, []byte("/*JS*/"), script, 1)
	out = bytes.Replace(out, []byte("/*DATA*/null"), b, 1)
	out = bytes.Replace(out, []byte("/*LIVE*/false"), []byte(fmt.Sprint(local)), 1)
	return out, nil
}

func writeOnce(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".orbit-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if er := f.Close(); e == nil {
		e = er
	}
	if e != nil {
		return e
	}
	return os.Link(f.Name(), path)
}

type archive struct {
	mu  sync.Mutex
	dir string
}

type item struct {
	ID   string
	When int64
	Size int64
}

func (a *archive) list() ([]item, error) {
	entries, e := os.ReadDir(a.dir)
	if e != nil {
		return nil, e
	}
	out := []item{}
	for _, f := range entries {
		if !f.Type().IsRegular() || !strings.HasPrefix(f.Name(), "duel-") || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(f.Name(), "duel-"), ".json")
		if !codeOK.MatchString(id) {
			continue
		}
		info, err := f.Info()
		if err != nil {
			continue
		}
		out = append(out, item{id, info.ModTime().UnixMilli(), info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].When > out[j].When })
	return out, nil
}

func (a *archive) path(id string) string { return filepath.Join(a.dir, "duel-"+id+".json") }
func (a *archive) save(r duel.Record) error {
	if !codeOK.MatchString(r.ID) {
		return fmt.Errorf("bad id")
	}
	if e := duel.Verify(r); e != nil {
		return e
	}
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	if len(b) > maxFile {
		return fmt.Errorf("trace too large")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	dst := a.path(r.ID)
	if old, err := os.ReadFile(dst); err == nil {
		if bytes.Equal(b, old) {
			return nil
		}
		return fmt.Errorf("conflicting match ID")
	} else if !os.IsNotExist(err) {
		return err
	}
	items, e := a.list()
	if e != nil {
		return e
	}
	if len(items) >= 64 {
		return fmt.Errorf("64 份记录已满，请导出或移动旧记录")
	}
	return writeOnce(dst, b)
}
