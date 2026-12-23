package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/Anthonyz5527083/game-server/internal/duel"
)

//go:embed samples/compat.json
var compat []byte

//go:embed samples/guard.json
var guarded []byte

const host = "127.0.0.1:7979"

var codeOK = regexp.MustCompile("^[A-Z2-7]{10}$")

type request struct {
	Action, Code string
	Seq          uint32
	X, Y         float64
}

type status struct {
	Code        string
	Seat        int
	Key         string `json:",omitempty"`
	Seq         uint32
	Phase, Save string
	Current     duel.Frame
}

type room struct {
	sync.Mutex
	id                    string
	keys                  [2]string
	origin, created, last time.Time
	g                     *duel.Game
	rec                   duel.Record
	pending               []duel.Input
	phase, save           string
}

type server struct {
	sync.Mutex
	rooms map[string]*room
	files *archive
	home  []byte
}

func initialize(dir string) (*server, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	a, e := duel.Analyze(duel.Scenario(), 550)
	if e != nil {
		return nil, e
	}
	p, e := page(report{Duel: &a}, true)
	return &server{rooms: map[string]*room{}, files: &archive{dir: dir}, home: p}, e
}

func (s *server) create(bot bool) (*room, error) {
	s.Lock()
	defer s.Unlock()
	if len(s.rooms) >= 32 {
		return nil, fmt.Errorf("房间暂满，已结束对局会在两分钟后释放")
	}
	id := rand.Text()[:10]
	for s.rooms[id] != nil {
		id = rand.Text()[:10]
	}
	now := time.Now()
	m := &room{id: id, g: duel.New(duel.StopMS), phase: "waiting", created: now, last: now,
		rec: duel.Record{Schema: duel.Schema, Rules: duel.Rules, ID: id, Source: "duo"}}
	m.keys[0] = rand.Text()
	if bot {
		m.phase = "playing"
		m.rec.Source = "bot"
		m.origin = now
	}
	s.rooms[id] = m
	go s.run(m)
	return m, nil
}

func (m *room) tick(now time.Time) bool {
	m.Lock()
	defer m.Unlock()
	if m.phase == "waiting" {
		if now.Sub(m.created) > 2*time.Minute || now.Sub(m.last) >= 10*time.Second {
			m.phase = "expired"
			return true
		}
		return false
	}
	if m.phase != "playing" {
		return true
	}
	ms := now.Sub(m.origin).Milliseconds()
	if ms <= m.g.Current().MS {
		return false
	}
	if len(m.pending) > 0 && ms < m.pending[len(m.pending)-1].At {
		return false
	}
	if m.rec.Source == "bot" {
		m.pending = append(m.pending, duel.Chase(m.g.Current(), 2, m.g.Seq(1)+1, ms, .68))
	}
	f, e := m.g.Step(ms, m.pending)
	if e != nil {
		m.phase = "invalid"
		log.Print(e)
		return true
	}
	m.pending = m.pending[:0]
	m.rec.Frames = append(m.rec.Frames, f)
	if f.End == "" {
		return false
	}
	m.phase = "finished"
	m.save = "saving"
	return true
}

func (s *server) run(m *room) {
	timer := time.NewTicker(time.Second / duel.Hz)
	for range timer.C {
		if m.tick(time.Now()) {
			break
		}
	}
	timer.Stop()
	m.Lock()
	finished := m.phase == "finished"
	r := m.rec
	m.Unlock()
	if finished {
		e := s.files.save(r)
		m.Lock()
		m.save = "saved"
		if e != nil {
			log.Print(e)
			m.save = "failed"
		}
		m.Unlock()
	}
	time.Sleep(2 * time.Minute)
	s.Lock()
	delete(s.rooms, m.id)
	s.Unlock()
}

func (s *server) process(c request, token string) (any, int) {
	fresh := c.Action == "bot" || c.Action == "create"
	var m *room
	if fresh {
		var e error
		m, e = s.create(c.Action == "bot")
		if e != nil {
			return e.Error(), 429
		}
	} else {
		s.Lock()
		m = s.rooms[c.Code]
		s.Unlock()
		if m == nil {
			return "房间不存在或已回收", 404
		}
	}
	m.Lock()
	defer m.Unlock()
	now := time.Now()
	i := 0
	switch c.Action {
	case "create", "bot":
	case "join":
		if m.phase != "waiting" || now.Sub(m.created) >= 2*time.Minute || now.Sub(m.last) >= 10*time.Second {
			return "该席位已使用或已过期", 409
		}
		i = 1
		m.keys[i] = rand.Text()
		m.phase = "playing"
		m.origin = now
	case "sync", "status", "leave", "record":
		if token == "" {
			return "需要席位凭证", 403
		}
		if token == m.keys[1] {
			i = 1
		} else if token != m.keys[0] {
			return "席位凭证不匹配", 403
		}
		if c.Action == "record" {
			if m.phase != "finished" {
				return "等待终局", 409
			}
			return m.rec, 200
		}
		if c.Action == "sync" || c.Action == "leave" {
			switch m.phase {
			case "waiting":
				if now.Sub(m.last) >= 10*time.Second || c.Action == "leave" {
					m.phase = "expired"
				} else {
					m.last = now
				}
			case "playing":
				if len(m.pending) >= duel.MaxBatch-1 {
					return "等待下一个 tick", 429
				}
				m.pending = append(m.pending, duel.Input{Seat: i + 1, At: now.Sub(m.origin).Milliseconds(), Seq: c.Seq, X: c.X, Y: c.Y, Leave: c.Action == "leave"})
			}
		}
	default:
		return "未知操作", 400
	}
	state := status{Code: m.id, Seat: i + 1, Seq: m.g.Seq(i), Phase: m.phase, Save: m.save, Current: m.g.Current()}
	for _, p := range m.pending {
		if p.Seat == i+1 && p.Seq > state.Seq {
			state.Seq = p.Seq
		}
	}
	if fresh || c.Action == "join" {
		state.Key = m.keys[i]
	}
	return state, 200
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.Host != host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+host) {
		w.WriteHeader(403)
		return
	}
	path, q := r.URL.Path, r.URL.Query()
	if r.Method == "GET" && path == "/" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(s.home)
		return
	}
	respond := func(data any, code int) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(data)
	}
	if r.Method == "GET" && path == "/example" {
		b := compat
		if q.Get("guard") == "1" {
			b = guarded
		}
		p, e := analyze(b, 550)
		if e != nil {
			respond(e.Error(), 500)
			return
		}
		respond(p, 200)
		return
	}
	if r.Method == "GET" && path == "/cases" {
		if id := q.Get("id"); id != "" {
			if !codeOK.MatchString(id) {
				respond("无效局号", 400)
				return
			}
			f, e := os.Open(s.files.path(id))
			if e != nil {
				respond("该记录不存在", 404)
				return
			}
			defer f.Close()
			b, e := read(f)
			if e != nil {
				respond("文件过大", 400)
				return
			}
			p, e := analyze(b, 550)
			if e != nil {
				respond(e.Error(), 422)
				return
			}
			respond(p, 200)
			return
		}
		v, e := s.files.list()
		if e != nil {
			respond("读取归档失败", 500)
			return
		}
		respond(v, 200)
		return
	}
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
		w.WriteHeader(403)
		return
	}
	switch path {
	case "/api":
		var c request
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.X < -1 || c.X > 1 || c.Y < -1 || c.Y > 1 {
			respond("输入无效", 400)
			return
		}
		body, code := s.process(c, r.Header.Get("X-Seat-Key"))
		respond(body, code)
	case "/analyze", "/download":
		delay := int64(550)
		if q.Has("ms") {
			delay, _ = strconv.ParseInt(q.Get("ms"), 10, 64)
		}
		raw, e := read(r.Body)
		if e != nil {
			respond(e.Error(), 400)
			return
		}
		p, e := analyze(raw, delay)
		if e != nil {
			respond(e.Error(), 422)
			return
		}
		if path == "/download" {
			b, e := page(p, false)
			if e != nil {
				respond(e.Error(), 500)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Disposition", "attachment; filename=orbit.html")
			w.Write(b)
			return
		}
		respond(p, 200)
	default:
		http.NotFound(w, r)
	}
}
