package main

import (
	"encoding/binary"
	"math"
)

// The separation model already masks non-speech. Use its silent intervals
// to learn the microphone noise floor, never training on an active track.
// Only band powers span input blocks, not extra copies of microphone audio.
type bandPower [4]float64
type crossover [3]float64

// Adjacent differences of low-pass outputs sum back to x at unity gain.
func (c *crossover) split(x float64) bandPower {
	for i, k := range [...]float64{0.047, 0.21, 0.59} { // ~120, 600, 2300 Hz at 16 kHz
		c[i] += k * (x - c[i])
	}
	return bandPower{c[0], c[1] - c[0], c[2] - c[1], x - c[2]}
}

type guidedFilter struct {
	strength int
	mic      crossover
	delay    [lookaheadUS / frameUS]bandPower
	seen     int
	floor    bandPower
	learned  int
	tracks   [4]crossover
	gain     [4]bandPower
}

func sample(b []byte) float64 { return float64(int16(binary.LittleEndian.Uint16(b))) }

// Match the worker's 400 ms lookahead and 16 kHz clock even for 44.1 kHz.
func (f *guidedFilter) reference(frame []byte) (bandPower, bool) {
	var energy bandPower
	for i := 0; i < 320; i++ {
		start, end := i*(len(frame)/2)/320, (i+1)*(len(frame)/2)/320
		var x float64
		for j := start; j < max(end, start+1); j++ {
			x += sample(frame[j*2:])
		}
		for b, v := range f.mic.split(x / float64(max(1, end-start))) {
			energy[b] += v * v
		}
	}
	i := f.seen % len(f.delay)
	ref := f.delay[i]
	f.delay[i] = energy
	f.seen++
	return ref, f.seen > len(f.delay)
}

func (f *guidedFilter) process(raw, tracks []byte) {
	n := len(raw) / hop
	for frame := 0; frame < hop; frame++ {
		ref, valid := f.reference(raw[frame*n : (frame+1)*n])
		block := tracks[frame*320*8 : (frame+1)*320*8]
		silent := true
		for _, v := range block {
			if v != 0 {
				silent = false
				break
			}
		}
		if silent && valid {
			f.learned++
			for b, p := range ref {
				// Reject brief loud outliers once the floor has settled.
				if f.learned > 10 {
					p = min(p, 4*f.floor[b]+320*100)
				}
				f.floor[b] += (p - f.floor[b]) / float64(min(f.learned, 40))
			}
		}
		for ch := range f.tracks {
			f.clean(block, ch)
		}
	}
}

func (f *guidedFilter) clean(block []byte, ch int) {
	var power bandPower
	var bands [320]bandPower
	active := false
	for i := range bands {
		x := sample(block[8*i+2*ch:])
		active = active || x != 0
		bands[i] = f.tracks[ch].split(x)
		for b, v := range bands[i] {
			power[b] += v * v
		}
	}
	g := &f.gain[ch]
	if !active || f.learned < 5 {
		*g = bandPower{1, 1, 1, 1}
		if !active {
			f.tracks[ch] = crossover{}
		}
		return
	}
	var step bandPower
	depth := [...]float64{0.78, 0.55, 0.92}[f.strength]
	for b, p := range power {
		noise := f.floor[b]
		target := 1 - depth*noise/(noise+p+1)
		// Restore speech faster than we attenuate background.
		speed := 0.35
		if target > g[b] {
			speed = 0.9
		}
		step[b] = (target - g[b]) * speed / 320
	}
	for i, row := range bands {
		var y float64
		for b, v := range row {
			g[b] += step[b]
			y += g[b] * v
		}
		if sample(block[8*i+2*ch:]) != 0 {
			binary.LittleEndian.PutUint16(block[8*i+2*ch:], uint16(int16(math.Round(max(-32768, min(32767, y))))))
		}
	}
}
