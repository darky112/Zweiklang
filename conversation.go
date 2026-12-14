package main

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Only release a pair once both directions have been tested.
type pair struct{ First, Second, Left, Right string }

var pairs = []pair{{"de", "ru", "Deutsch", "Russisch"}}

func (p pair) other(lang string) string {
	switch lang {
	case p.First:
		return p.Second
	case p.Second:
		return p.First
	}
	return ""
}

type streamSpec struct {
	pair
	rate int
}
type event struct {
	Start               int64 // audio offset in microseconds, scoped to this WebSocket
	End                 int64
	wordStart, wordEnd  int64
	Track               int // 0 for mono, 1 to 4 for separated tracks
	Text, Lang, Speaker string
	Final, Ready        bool
}
type Transcriber interface {
	Run(context.Context, streamSpec, <-chan []byte, chan<- event) error
}
type Translator interface {
	Translate(ctx context.Context, source, target, original string) (string, error)
}
type message struct {
	Report                                   *performance `json:",omitempty"`
	GPUName                                  string       `json:",omitempty"`
	Type                                     string
	Microphone                               string `json:",omitempty"`
	Seconds                                  int    `json:",omitempty"`
	ID                                       int64
	Track                                    int
	Failed                                   bool
	Retire                                   *int64 `json:",omitempty"`
	Text, Lang, Speaker, Translation, Target string
}

type segment struct {
	event
	origin    time.Time
	mic       string
	counted   bool
	chosen    string
	requested map[string]bool
	results   map[string]string
}
type job struct {
	id             int64
	src, dst, text string
}
type result struct {
	job
	text string
	err  error
}
type conversation struct {
	pair
	shared         bool
	segments       map[int64]*segment
	latest         [5]int64
	retiredThrough int64
	jobs           chan job
}

func newConversation(p pair) *conversation {
	return &conversation{pair: p, retiredThrough: -1, segments: make(map[int64]*segment), jobs: make(chan job, 32)}
}

// Keep only recent correction data in server memory. Older cards stay readable
// in the tab. The watermark also rejects duplicates after eviction.
const correctionWindow = 300

var busy = errors.New("stream limit")

func (c *conversation) accept(e event) (message, error) {
	if strings.TrimSpace(e.Text) == "" || e.Start < 0 || e.Track < 0 || e.Track > 4 {
		return message{}, nil
	}
	// All results of a stream use the same time base. Include the channel
	// in the sortable id so simultaneous contributions never collide.
	if e.Track != 0 {
		e.Start = e.Start*8 + int64(e.Track)
	}
	if e.Start <= c.retiredThrough || c.segments[e.Start] != nil {
		return message{}, nil
	}
	if len(e.Text) > 12000 {
		return message{}, busy
	}
	if c.other(e.Lang) == "" {
		e.Lang = ""
	}
	if !e.Final {
		if e.Start < c.latest[e.Track] {
			return message{}, nil
		}
		c.latest[e.Track] = e.Start
		return message{Type: "partial", ID: e.Start, Track: e.Track, Speaker: e.Speaker, Text: e.Text, Lang: e.Lang}, nil
	}
	c.latest[e.Track] = max(c.latest[e.Track], e.Start)
	if c.shared && e.Track == 0 && e.End > e.Start {
		for _, s := range c.segments {
			if sameAudio(e, s.event) {
				return message{Type: "dismiss", ID: e.Start, Track: e.Track}, nil
			}
		}
	}
	var retired *int64
	if len(c.segments) == correctionWindow {
		oldest := e.Start
		for id := range c.segments {
			oldest = min(oldest, id)
		}
		if oldest == e.Start {
			return message{}, nil
		}
		delete(c.segments, oldest)
		c.retiredThrough = oldest
		retired = &oldest
	}
	c.segments[e.Start] = &segment{event: e, requested: map[string]bool{}, results: map[string]string{}}
	m, err := c.choose(e.Start, e.Lang)
	m.Retire = retired
	return m, err
}

func (c *conversation) choose(id int64, lang string) (message, error) {
	s := c.segments[id]
	if s == nil || lang != "" && c.other(lang) == "" {
		return message{}, nil
	}
	s.chosen = lang
	if lang != "" && !s.requested[lang] {
		select {
		case c.jobs <- job{id, lang, c.other(lang), s.Text}:
			s.requested[lang] = true
			delete(s.results, lang)
		default:
			s.results[lang] = ""
		}
	}
	return s.view(c.pair), nil
}
func (s *segment) view(p pair) message {
	text, done := s.results[s.chosen]
	return message{Type: "segment", ID: s.Start, Track: s.Track, Text: s.Text, Lang: s.chosen, Target: p.other(s.chosen), Translation: text, Failed: done && text == "", Speaker: s.Speaker, Microphone: s.mic}
}

func (c *conversation) complete(r result) message {
	s := c.segments[r.id]
	if s == nil {
		return message{}
	}
	if r.err != nil || strings.TrimSpace(r.text) == "" {
		delete(s.requested, r.src)
		r.text = ""
	}
	s.results[r.src] = r.text
	if s.chosen != r.src {
		return message{}
	}
	return s.view(c.pair)
}

// The stream loop applies completed translations by id, independent of worker order.
func (c *conversation) worker(ctx context.Context, t Translator, out chan<- result) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-c.jobs:
			if ctx.Err() != nil {
				return
			}
			request, cancel := context.WithTimeout(ctx, 7*time.Second)
			translated, err := t.Translate(request, j.src, j.dst, j.text)
			cancel()
			select {
			case out <- result{j, translated, err}:
			case <-ctx.Done():
				return
			}
		}
	}
}

type demo struct{}

var examples = [][2]string{
	{"Schön, dass ihr da seid!", "Как хорошо, что вы здесь!"},
	{"Wann fährt der nächste Zug?", "Когда отправляется следующий поезд?"},
	{"Wir haben noch zwanzig Minuten.", "У нас ещё двадцать минут."},
	{"Dann trinken wir noch einen Kaffee.", "Тогда выпьем ещё кофе."},
}

func (demo) Run(ctx context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	select {
	case out <- event{Ready: true}:
	case <-ctx.Done():
		return ctx.Err()
	}
	clock := time.NewTicker(800 * time.Millisecond)
	defer clock.Stop()
	step := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-audio: // Optional microphone check. Discard frames immediately.
		case <-clock.C:
			i := step / 5
			n := step % 5
			step++
			if n > 2 {
				continue
			}
			// Every second turn in a six-turn cycle simulates three simultaneous voices.
			voices := 1
			if i%6 == 1 {
				voices = 3
			}
			for voice := 0; voice < voices; voice++ {
				lang := s.First
				if (i+voice)%2 == 1 {
					lang = s.Second
				}
				line := examples[(i+voice)%len(examples)]
				txt := line[0]
				if lang == "ru" {
					txt = line[1]
				}
				if n < 2 {
					words := strings.Fields(txt)
					txt = strings.Join(words[:max(1, len(words)*(n+1)/3)], " ")
				}
				if i%6 == 4 {
					lang = ""
				}
				select {
				case out <- event{Start: int64(i) * 4000000, Track: voice + 1, Speaker: string(rune('A' + voice)), Text: txt, Lang: lang, Final: n == 2}:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
	}
}

func (demo) Translate(ctx context.Context, src, dst, text string) (string, error) {
	for _, line := range examples {
		if text == line[0] || text == line[1] {
			if dst == "ru" {
				return line[1], nil
			}
			return line[0], nil
		}
	}
	return "", errors.New("unknown demo line")
}

// Only collapse equivalent finals covering the same audio. Repetitions
// outside the interval and contributions from different speakers survive.
func sameAudio(a, b event) bool {
	if a.Track != b.Track || a.Lang != b.Lang || a.Speaker != b.Speaker || a.End <= a.Start || b.End <= b.Start {
		return false
	}
	if max(a.Start, b.Start)-min(a.Start, b.Start) > 200000 {
		return false
	}
	overlap := min(a.End, b.End) - max(a.Start, b.Start)
	if overlap*10 < 7*max(a.End-a.Start, b.End-b.Start) {
		return false
	}
	clean := func(v string) string { return strings.TrimRight(strings.Join(strings.Fields(v), " "), ".!?…") }
	return strings.EqualFold(clean(a.Text), clean(b.Text))
}
