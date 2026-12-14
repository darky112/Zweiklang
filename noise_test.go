package main

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

func TestGuidedNoiseFilter(t *testing.T) {
	for _, rate := range []int{8000, 16000, 44100, 48000, 96000} {
		raw := make([]byte, hop*2*rate/50)
		tone := func(i, rate int, level float64) uint16 {
			return uint16(int16(level * math.Sin(2*math.Pi*100*float64(i)/float64(rate))))
		}
		for i := range len(raw) / 2 {
			binary.LittleEndian.PutUint16(raw[2*i:], tone(i, rate, 1200))
		}
		last := 1.0
		for _, strength := range []int{1, 0, 2} {
			f := guidedFilter{strength: strength}
			out := make([]byte, outputSize)
			f.process(raw, out)
			if f.learned != 20 {
				t.Fatal("lookahead", f.learned)
			}
			for i := range len(out) / 8 {
				binary.LittleEndian.PutUint16(out[8*i:], tone(i, 16000, 1200))
				binary.LittleEndian.PutUint16(out[8*i+2:], tone(i, 16000, 16000))
			}
			f.process(raw, out)
			if f.learned != 20 {
				t.Fatal("learned during active voice")
			}
			var low, high float64
			for i := range len(out) / 8 {
				low += math.Pow(sample(out[8*i:]), 2)
				high += math.Pow(sample(out[8*i+2:]), 2)
				if binary.LittleEndian.Uint32(out[8*i+4:]) != 0 {
					t.Fatal("channel leak")
				}
			}
			ratio := math.Sqrt(low*16/outputSize) / 1200
			strong := math.Sqrt(high*16/outputSize) / 16000
			if ratio >= last || ratio > 0.85 || strong < 0.97 {
				t.Fatal(rate, strength, ratio, strong)
			}
			if rate == 48000 {
				t.Logf("strength=%d relative RMS: quiet %.3f, loud %.3f", strength, ratio, strong)
			}
			last = ratio
		}
	}
}

func TestNoiseStrength(t *testing.T) {
	f := adminFixture(t)
	const change = "action=settings&mode=demo&minutes=60&daily=120&noise_strength="
	for _, value := range []string{"-1", "3", "abc"} {
		f.change(t, change+value, 400)
	}
	f.change(t, change+"2", 303)
	f.app.noiseStrength = 0
	if err := f.app.loadSettings(); err != nil || f.app.noiseStrength != 2 {
		t.Fatal(err, f.app.noiseStrength)
	}
	if !strings.Contains(f.getPage("/admin?view=settings").Body.String(), "noise_strength") {
		t.Fatal("missing strength")
	}
	for _, query := range []string{"noise=ai", "noise=bad", "noise=ai&gpu=1&shared=1&check=1"} {
		ws := tableDial(t, f, "/stream?a=de&b=ru&mode=demo&rate=48000&"+query)
		if m := takePacket(t, ws, "error"); !strings.Contains(m.Text, "Filter") && !strings.Contains(m.Text, "Modal") {
			t.Fatal(m)
		}
		ws.Close()
	}
}
