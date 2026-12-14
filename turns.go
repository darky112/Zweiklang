package main

import (
	"context"
	"math"
	"strings"
	"time"
)

// A final ASR fragment is immutable, but need not end a speaker's turn.
// Keep confirmed text separate from the replaceable interim hypothesis.
const (
	quietWait    = 1500 * time.Millisecond
	maxTurnWait  = 6 * time.Second
	maxTurnBytes = 4000
)

type turnBuffer struct {
	confirmed, interim event
	previousFinal      event
	deadline, limit    time.Time
	seen               map[int64]bool
	latest             int64
}

// Only split a mixed result when every word can be mapped to the transcript.
// Reuse the original tokens so no punctuation or unaligned words disappear.
func (r dgResult) parts(e event) []event {
	words := r.Channel.Alternatives[0].Words
	whole := []event{e}
	if len(words) < 2 {
		return whole
	}
	tokens := strings.Fields(e.Text)
	if len(tokens) != len(words) {
		return whole
	}
	var parts []event
	for i, w := range words {
		if !strings.EqualFold(tokens[i], w.Word) && !strings.EqualFold(tokens[i], w.Punctuated) {
			return whole
		}
		language, speaker := w.Language, ""
		if language == "" {
			language = e.Lang
		}
		if w.Speaker != nil && *w.Speaker >= 0 && *w.Speaker < 26 {
			speaker = string(rune('A' + *w.Speaker))
		}
		if i == 0 || parts[len(parts)-1].Lang != language || parts[len(parts)-1].Speaker != speaker {
			start := e.Start
			if i > 0 {
				start = int64(math.Round(w.Start * 1e6))
				if start <= parts[len(parts)-1].Start {
					return whole
				}
			}
			parts = append(parts, event{Start: start, wordStart: int64(math.Round(w.Start * 1e6)), Text: tokens[i], Lang: language, Speaker: speaker, Final: true})
		} else {
			parts[len(parts)-1].Text += " " + tokens[i]
		}
		parts[len(parts)-1].wordEnd = int64(math.Round(w.End * 1e6))
	}
	if len(parts) < 2 {
		return whole
	}
	for i := 1; i < len(parts); i++ {
		parts[i-1].End = parts[i].Start
	}
	parts[len(parts)-1].End = e.End
	return parts
}

func (b *turnBuffer) flush() []event {
	if b.confirmed.Text == "" {
		return nil
	}
	e := b.confirmed
	b.confirmed = event{}
	b.deadline = time.Time{}
	return []event{e}
}

func (b *turnBuffer) preview() []event {
	e := b.confirmed
	if e.Text == "" {
		e = b.interim
	} else if b.interim.Text != "" {
		e.Text += " " + b.interim.Text
		if e.Lang != b.interim.Lang {
			e.Lang = ""
		}
		if e.Speaker != b.interim.Speaker {
			e.Speaker = ""
		}
	}
	if e.Text == "" {
		return nil
	}
	e.Final = false
	return []event{e}
}

func (b *turnBuffer) expire() []event {
	return append(b.flush(), b.preview()...)
}

func (b *turnBuffer) push(r dgResult, now time.Time) []event {
	if r.Type != "Results" {
		return nil
	}
	e := r.parse()
	e.Text = strings.TrimSpace(e.Text)
	if e.Text == "" {
		if r.SpeechFinal && r.Start*1e6 >= float64(b.latest) {
			return b.expire()
		}
		return nil
	}
	if e.Start < 0 {
		return nil
	}
	if b.seen[e.Start] {
		if r.SpeechFinal && e.Start == b.latest && b.confirmed.Text != "" {
			return b.expire()
		}
		return nil
	}
	if !r.Final {
		if e.Start < b.latest || e.Start < b.interim.Start {
			return nil
		}
		b.interim = e
	} else {
		if b.seen == nil {
			b.seen = make(map[int64]bool)
		}
		b.seen[e.Start] = true
		// Suppress shifted retransmissions before concatenating fragments.
		if b.confirmed.Text != "" && sameAudio(e, b.previousFinal) {
			if b.interim.Start == e.Start {
				b.interim = event{}
			}
			if r.SpeechFinal {
				return b.expire()
			}
			return b.preview()
		}
		// Never attach a delayed fragment to a later speaker.
		if e.Start < b.latest {
			return r.parts(e)
		}
		b.previousFinal = e
		b.latest = e.Start
		if b.interim.Start <= e.Start {
			b.interim = event{}
		}
	}
	var out []event
	if r.Final {
		for _, piece := range r.parts(e) {
			prev := b.confirmed
			if prev.Text != "" && (piece.Lang != prev.Lang || piece.Speaker != prev.Speaker ||
				piece.Lang == "" || len(prev.Text)+len(piece.Text)+1 > maxTurnBytes ||
				piece.Start-prev.Start >= maxTurnWait.Microseconds()) {
				out = append(out, b.flush()...)
			}
			if b.confirmed.Text == "" {
				b.confirmed = piece
				b.limit = now.Add(maxTurnWait)
			} else {
				b.confirmed.Text += " " + piece.Text
				b.confirmed.End = piece.End
				b.confirmed.wordEnd = piece.wordEnd
			}
		}
		if r.SpeechFinal {
			out = append(out, b.flush()...)
		}
	}
	if b.confirmed.Text != "" {
		b.deadline = now.Add(quietWait)
		if b.deadline.After(b.limit) {
			b.deadline = b.limit
		}
		if !now.Before(b.deadline) {
			out = append(out, b.flush()...)
		}
	}
	return append(out, b.preview()...)
}

type resultReader interface{ ReadJSON(any) error }

func readTurns(ctx context.Context, ws resultReader, out chan<- event) error {
	incoming := make(chan dgResult)
	go func() {
		defer close(incoming)
		for {
			var r dgResult
			if ws.ReadJSON(&r) != nil || r.Type == "Error" {
				return
			}
			select {
			case incoming <- r:
			case <-ctx.Done():
				return
			}
		}
	}()
	var b turnBuffer
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		var tick <-chan time.Time
		if !b.deadline.IsZero() {
			timer.Reset(time.Until(b.deadline))
			tick = timer.C
		}
		var batch []event
		select {
		case <-ctx.Done():
			return ctx.Err()
		case r, ok := <-incoming:
			if !ok {
				return providerFailure
			}
			batch = b.push(r, time.Now())
		case <-tick:
			batch = b.expire()
		}
		for _, e := range batch {
			select {
			case out <- e:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}
