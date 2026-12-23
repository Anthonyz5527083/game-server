package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anthonyz5527083/game-server/internal/duel"
)

func testSrv(t *testing.T) *server {
	t.Helper()
	s, e := initialize(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return s
}

func TestAPIAndSeatRace(t *testing.T) {
	s := testSrv(t)
	v, statusCode := s.process(request{Action: "create"}, "")
	if statusCode != 200 {
		t.Fatal(statusCode)
	}
	a := v.(status)
	done := make(chan status, 16)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, c := s.process(request{Action: "join", Code: a.Code}, "")
			if c == 200 {
				done <- m.(status)
			} else if c != 409 {
				t.Errorf("join code %d", c)
			}
		}()
	}
	wg.Wait()
	close(done)
	if len(done) != 1 {
		t.Fatal("seat count", len(done))
	}
	seat := <-done
	if a.Key == seat.Key || a.Seat != 1 || seat.Seat != 2 {
		t.Fatal("seat binding")
	}
	act := func(action, token string, expect int) any {
		v, c := s.process(request{Action: action, Code: a.Code, Seq: 1, X: 1}, token)
		if c != expect {
			t.Fatalf("%s %v != %v", action, c, expect)
		}
		return v
	}
	act("sync", "", 403)
	act("record", a.Key, 409)
	act("leave", "bad", 403)
	if act("sync", a.Key, 200).(status).Key != "" {
		t.Fatal("seat key leaked")
	}
	act("leave", seat.Key, 200)
	end := time.Now().Add(2 * time.Second)
	for act("status", a.Key, 200).(status).Save != "saved" {
		if time.Now().After(end) {
			t.Fatal("archive timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
	act("leave", a.Key, 200)
	rec := act("record", seat.Key, 200).(duel.Record)
	if rec.Frames[len(rec.Frames)-1].Winner != 1 {
		t.Fatal("winner changed")
	}
	raw, _ := json.Marshal(rec)
	if bytes.Contains(raw, []byte(a.Key)) || bytes.Contains(raw, []byte(seat.Key)) {
		t.Fatal("seat key exported")
	}
	if e := s.files.save(rec); e != nil {
		t.Fatal(e)
	}
	again, e := initialize(s.files.dir)
	if e != nil {
		t.Fatal(e)
	}
	v2, e := again.files.list()
	if e != nil || len(v2) != 1 || v2[0].ID != a.Code {
		t.Fatal("lost after restart")
	}
	rec.Source = "bot"
	if s.files.save(rec) == nil {
		t.Fatal("file overwritten")
	}
}

func TestHandler(t *testing.T) {
	s := testSrv(t)
	raw, _ := json.Marshal(duel.Scenario())
	bad := duel.Scenario()
	bad.Frames[40].Target[0] -= .05
	broken, _ := json.Marshal(bad)
	for _, tc := range []struct {
		url, method, body, origin string
		code                      int
		contains                  string
	}{
		{"/", "GET", "", "", 200, "const local=true"},
		{"/api", "POST", `{"Action":"bot","Score":8}`, "", 400, ""},
		{"/api", "POST", `{"Action":"create"}`, "https://example.org", 403, ""},
		{"/api", "POST", `{"Action":"sync","X":2}`, "", 400, ""},
		{"/api", "POST", `{"Action":"join"}`, "", 404, ""},
		{"/api", "POST", `{"Action":"bot"}`, "", 200, "playing"},
		{"/cases", "GET", "", "", 200, "[]"},
		{"/cases?id=outside", "GET", "", "", 400, ""},
		{"/download", "POST", string(raw), "", 200, "const local=false"},
		{"/analyze", "POST", string(broken), "", 422, "T41 Target"},
		{"/analyze", "POST", string(raw), "", 200, `"Decision":41`},
		{"/analyze?ms=500", "POST", string(raw), "", 200, `"Decision":0`},
		{"/analyze", "POST", `{"Schema":"old"}`, "", 422, "unknown schema"},
	} {
		req := httptest.NewRequest(tc.method, "http://"+host+tc.url, strings.NewReader(tc.body))
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.contains) {
			t.Errorf("%s want %v %v got %v %.120s", tc.url, tc.code, tc.contains, w.Code, w.Body.String())
		}
	}
}

func TestOfflineBundles(t *testing.T) {
	d, e := duel.Analyze(duel.Scenario(), 550)
	if e != nil {
		t.Fatal(e)
	}
	b, e := page(report{Duel: &d}, false)
	if e != nil || !bytes.Contains(b, []byte("samples=[{")) || !bytes.Contains(b, []byte("orbit.room/1")) {
		t.Fatal("missing native samples")
	}
	d.Record.ID = "SOMEPLAYER"
	b, e = page(report{Duel: &d}, false)
	if e != nil || !bytes.Contains(b, []byte("samples=null")) || bytes.Contains(b, []byte("orbit.room/1")) {
		t.Fatal("user report included another match")
	}
	for i, sample := range [][]byte{compat, guarded} {
		p, e := analyze(sample, 550)
		if e != nil || p.Stats.FirstChange != 26 || p.Stats.Ignored != i || p.Stats.Ticks != 49 {
			t.Fatal("native example drift", e)
		}
	}
}

func TestCLI(t *testing.T) {
	dir := t.TempDir()
	sample := filepath.Join(dir, "demo.json")
	page := filepath.Join(dir, "page.html")
	for _, tc := range []struct {
		code int
		args []string
	}{{0, []string{"demo", sample}}, {2, []string{"demo", sample}}, {0, []string{"verify", sample}}, {0, []string{"compare", sample, "500"}}, {3, []string{"compare", sample, "550"}}, {0, []string{"report", sample, page}}, {2, []string{"report", sample, page}}, {2, []string{"verify", page + "x"}}, {1, []string{"verify", page}}} {
		var out bytes.Buffer
		if c := run(tc.args, &out, &out); c != tc.code {
			t.Fatal(tc.args, c, out.String())
		}
	}
}

func TestFileBoundsAndCanonicalArrays(t *testing.T) {
	if _, e := read(io.LimitReader(strings.NewReader(strings.Repeat("x", maxFile+1)), maxFile+1)); e == nil {
		t.Fatal("read too much")
	}
	raw, _ := json.Marshal(duel.Scenario())
	for _, in := range [][]byte{bytes.Replace(raw, []byte(`"Score":[0,0]`), []byte(`"Score":[0,0,0]`), 1), bytes.Replace(raw, []byte(`"Score":[0,0]`), []byte(`"Score":[0]`), 1)} {
		if _, e := analyze(in, 550); e == nil {
			t.Fatal("bad array length")
		}
	}
	a := archive{dir: t.TempDir()}
	for i := 0; i < 64; i++ {
		if e := os.WriteFile(a.path(fmt.Sprintf("ROOMAAAA%c%c", 'A'+i/26, 'A'+i%26)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	r := duel.Scenario()
	r.ID = "AAAAAAAAAA"
	if a.save(r) == nil {
		t.Fatal("unbounded archive")
	}
}
