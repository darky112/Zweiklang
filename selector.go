package main

import (
	"encoding/binary"
	"math"
	"time"
)

// All phones deliver 20 ms frames, but their AudioContexts may run at
// different rates. Integrate each source interval into a 16 kHz sample.
func mono16(raw []byte) []byte {
	if len(raw) == 640 {
		return raw
	}
	n := len(raw) / 2
	out := make([]byte, 640)
	for i := 0; i < 320; i++ {
		sum := 0
		for x := i * n; x < (i+1)*n; {
			j := x / 320
			end := min((i+1)*n, (j+1)*320)
			sum += int(int16(binary.LittleEndian.Uint16(raw[j*2:]))) * (end - x)
			x = end
		}
		binary.LittleEndian.PutUint16(out[2*i:], uint16(sum/n))
	}
	return out
}

type microphone struct {
	frames       chan []byte
	primed       bool
	level, noise float64
	current      []byte
}

func (m *microphone) sample() float64 {
	m.current = nil
	// Drain every input on the same clock, including unselected microphones.
	// Do not play a backlog when another phone takes over.
	if m.frames == nil {
		return 0
	}
	for len(m.frames) > 9 {
		<-m.frames
	}
	if !m.primed && len(m.frames) < 4 {
		return 0
	}
	select {
	case frame := <-m.frames:
		m.primed = true
		m.current = mono16(frame)
	default:
		m.level *= 0.7
		m.primed = false
		return 0
	}
	var energy, delta, prev float64
	for i := 0; i < 640; i += 2 {
		x := float64(int16(binary.LittleEndian.Uint16(m.current[i:])))
		energy += x * x
		delta += (prev - x) * (prev - x)
		prev = x
	}
	rms := math.Sqrt(energy / 320)
	if m.noise == 0 {
		m.noise = 80
	}
	if rms < m.noise {
		m.noise += 0.12 * (rms - m.noise)
	} else {
		m.noise += 0.003 * (rms - m.noise)
	}
	// Discount persistent noise, low rumble and high-frequency hiss.
	score := 0.0
	if rms > max(90, m.noise*1.6) {
		ratio := delta / energy
		score = rms / math.Sqrt(max(50, m.noise)) * min(1, ratio*40) * min(1, 1.3/ratio)
	}
	m.level = 0.65*m.level + 0.35*score
	return m.level
}

type micSelector struct{ active, candidate, count, quiet int }

func (s *micSelector) next(seats []*seat) []byte {
	var best, active *seat
	var high, level float64
	for _, p := range seats {
		if !p.approved {
			continue
		}
		score := p.sample()
		if p.id == s.active {
			active = p
			level = score
		}
		if score > high {
			best = p
			high = score
		}
	}
	if high < 2 {
		s.quiet++
		if s.quiet >= 12 {
			s.active = 0
			active = nil
		}
	} else {
		s.quiet = 0
	}
	if best != nil && high >= 2 && (active == nil || high > level*1.65) {
		if s.candidate != best.id {
			s.candidate = best.id
			s.count = 0
		}
		s.count++
		if active == nil || s.count >= 6 {
			active = best
			s.active = best.id
			s.count = 0
		}
	} else {
		s.count = 0
	}
	if active == nil || active.current == nil {
		return make([]byte, 640)
	}
	return active.current
}

func (r *sharedRoom) mix(out chan<- []byte) {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	var selector micSelector
	ticks := 0
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-tick.C:
			r.mu.Lock()
			frame := selector.next(r.seats)
			if r.active != selector.active {
				r.active = selector.active
				r.changed = true
			}
			ticks++
			if ticks%10 == 0 && r.changed {
				select {
				case r.updates <- struct{}{}:
				default:
				}
			}
			r.mu.Unlock()
			select {
			case <-r.ctx.Done():
				return
			case out <- frame:
			default:
				r.cancel()
				return
			}
		}
	}
}
