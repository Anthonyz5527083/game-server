package room

import (
	"testing"
	"time"

	"github.com/Anthonyz5527083/game-server/internal/flight"
	"github.com/Anthonyz5527083/game-server/internal/sim"
)

type sinkConn struct{}

func (sinkConn) SendFrame([]byte) error { return nil }

// Compares the room critical path including 8 input calls and one broadcast.
// Rotate the in-memory recorder outside timing. Disk writes are not measured.
func BenchmarkTrace(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		name := "off"
		if enabled {
			name = "on"
		}
		b.Run(name, func(b *testing.B) {
			m := NewManager(Config{Capacity: 8})
			defer m.Close()
			for i := 1; i <= 8; i++ {
				m.QuickMatch(uint64(i), sinkConn{})
			}
			r := m.rooms[1]
			w, e := flight.New(b.TempDir())
			if e != nil {
				b.Fatal(e)
			}
			defer w.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if enabled && i%1000 == 0 {
					b.StopTimer()
					if r.trace != nil {
						r.trace.Finish()
					}
					r.trace = w.Start(time.Second / 20)
					for id := uint64(1); id <= 8; id++ {
						r.trace.Join(id)
					}
					b.StartTimer()
				}
				for id := uint64(1); id <= 8; id++ {
					m.Input(id, sim.Input{Seq: uint32(i), Dir: sim.Vec{X: 1}})
				}
				m.tick(r, .05)
			}
			b.StopTimer()
			if r.trace != nil {
				r.trace.Finish()
				r.trace = nil
			}
		})
	}
}
