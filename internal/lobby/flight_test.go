package lobby

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Anthonyz5527083/game-server/internal/flight"
	"github.com/Anthonyz5527083/game-server/internal/room"
)

func TestTraceFromTCP(t *testing.T) {
	dir := t.TempDir()
	w, err := flight.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	rooms := room.NewManager(room.Config{Capacity: 8, TickInterval: 50 * time.Millisecond, Flight: w})
	t.Cleanup(rooms.Close)
	e := newEnv(t, func(c *Config) { c.Rooms = rooms })
	a, b := e.loggedIn(931820443), e.loggedIn(931820444)
	id := a.roomReq(createRoom()).GetRoom().GetRoomId()
	b.roomReq(joinRoom(id))
	b.recvSnapshot()
	for seq := uint32(1); seq <= 12; seq++ {
		a.send(move(seq, 1, 0))
	}
	for i := 0; i < 20; i++ {
		if playerIn(b.recvSnapshot(), 931820443).GetLastInputSeq() == 12 {
			break
		}
	}
	a.nc.Close()
	b.nc.Close()
	waitFor(t, "complete room trace", func() bool { return w.Saved.Load() == 1 })
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(paths) != 1 {
		t.Fatal(paths)
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("93182044")) {
		t.Fatal("raw identity in trace")
	}
	var tape flight.Tape
	if e := json.Unmarshal(raw, &tape); e != nil {
		t.Fatal(e)
	}
	st, err := flight.Verify(tape)
	if err != nil || st.Moves != 12 || st.Joins != 2 || st.Ticks < 2 {
		t.Fatal(st, err)
	}
	t.Logf("TCP trace %+v", st)
	if file := os.Getenv("ORBIT_TEST_SAMPLE"); file != "" {
		if e := os.WriteFile(file, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
}

// A client sends #100, then retries #99 in the opposite direction. TCP
// preserves write order, but cannot prevent a client resending an older intent.
func TestTraceSequencePolicy(t *testing.T) {
	for _, guard := range []bool{false, true} {
		name := "compat"
		if guard {
			name = "guard"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			w, err := flight.New(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(w.Close)
			rooms := room.NewManager(room.Config{Capacity: 8, TickInterval: 50 * time.Millisecond, Flight: w, GuardSeq: guard})
			t.Cleanup(rooms.Close)
			e := newEnv(t, func(c *Config) { c.Rooms = rooms })
			a, b := e.loggedIn(71003954), e.loggedIn(71003955)
			id := a.roomReq(createRoom()).GetRoom().GetRoomId()
			b.roomReq(joinRoom(id))
			b.recvSnapshot()
			a.send(move(100, -1, 0))
			b.send(move(20, 0, -1))
			steps := 3
			if os.Getenv("ORBIT_TEST_DIR") != "" {
				steps = 24
			}
			for i := 0; i < steps; i++ {
				b.recvSnapshot()
			}
			a.send(move(99, 1, 0))
			var ack uint32
			for i := 0; i < steps; i++ {
				ack = playerIn(b.recvSnapshot(), 71003954).GetLastInputSeq()
			}
			want := uint32(99)
			if guard {
				want = 100
			}
			if ack != want {
				t.Fatal("wire ACK", ack, want)
			}
			a.nc.Close()
			b.nc.Close()
			waitFor(t, "write complete", func() bool { return w.Saved.Load() == 1 })
			paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
			if len(paths) != 1 {
				t.Fatal(paths)
			}
			raw, err := os.ReadFile(paths[0])
			if err != nil {
				t.Fatal(err)
			}
			var tape flight.Tape
			if e := json.Unmarshal(raw, &tape); e != nil {
				t.Fatal(e)
			}
			st, err := flight.Verify(tape)
			if err != nil || st.FirstChange == 0 || st.RecordedACK != want || st.AlternativeACK == want || (st.Ignored == 1) != guard {
				t.Fatal(st, err)
			}
			t.Logf("%+v", st)
			if folder := os.Getenv("ORBIT_TEST_DIR"); folder != "" {
				if e := os.WriteFile(filepath.Join(folder, name+".json"), raw, 0600); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}
