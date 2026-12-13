package main

import (
	"context"
	"encoding/json"
	"io"
	"net/url"
	"testing"
	"testing/synctest"
	"time"
)

func fragment(start float64, text, lang string, final, end bool) dgResult {
	var r dgResult
	if err := json.Unmarshal([]byte(`{"type":"Results","channel":{"alternatives":[{}]}}`), &r); err != nil {
		panic(err)
	}
	r.Start, r.Final, r.SpeechFinal = start, final, end
	a := &r.Channel.Alternatives[0]
	a.Transcript = text
	if lang != "" {
		a.Languages = []string{lang}
	}
	return r
}

func TestDiscussion(t *testing.T) {
	u, _ := url.Parse((deepgram{}).endpoint(streamSpec{pairs[0], 48000}))
	if u.Query().Get("endpointing") != "800" {
		t.Fatal("silence threshold")
	}
	var b turnBuffer
	c := newConversation(pairs[0])
	now := time.Now()
	push := func(r dgResult) []event {
		t.Helper()
		now = now.Add(300 * time.Millisecond)
		es := b.push(r, now)
		for _, e := range es {
			if _, err := c.accept(e); err != nil {
				t.Fatal(err)
			}
		}
		return es
	}
	one := fragment(0, "Ich glaube,", "de", true, false)
	if es := push(one); len(es) != 1 || es[0].Final {
		t.Fatal(es)
	}
	push(fragment(1, "wir", "de", false, false))
	if es := push(fragment(1, "wir sollten", "de", false, false)); len(es) != 1 || es[0].Text != "Ich glaube, wir sollten" {
		t.Fatal(es)
	}
	if len(c.jobs) != 0 {
		t.Fatal("premature translation")
	}
	push(one)
	two := fragment(1, "wir sollten warten.", "de", true, true)
	push(two)
	push(two)
	push(fragment(0, "alt", "de", false, false))
	if len(c.jobs) != 1 {
		t.Fatal("translations", len(c.jobs))
	}
	if j := <-c.jobs; j.text != "Ich glaube, wir sollten warten." || j.src != "de" || j.dst != "ru" {
		t.Fatal(j)
	}
	push(fragment(3, "Нет,", "ru", true, false))
	push(fragment(4, "Doch!", "de", true, true))
	if len(c.jobs) != 2 {
		t.Fatal("mixed language turns")
	}
	if j := <-c.jobs; j.text != "Нет," || j.dst != "de" {
		t.Fatal(j)
	}
	if j := <-c.jobs; j.text != "Doch!" || j.dst != "ru" {
		t.Fatal(j)
	}
	push(fragment(2, "Да!", "ru", true, true))
	if len(c.jobs) != 1 || (<-c.jobs).id != 2000000 {
		t.Fatal("late final")
	}
}

func TestChangeWithinOneFinal(t *testing.T) {
	r := fragment(1, "Ja, sofort! Нет! Да.", "", true, true)
	a := &r.Channel.Alternatives[0]
	first, second := 0, 1
	a.Words = []dgWord{
		{Punctuated: "Ja,", Language: "de", Speaker: &first, Start: 1.1},
		{Punctuated: "sofort!", Language: "de", Speaker: &first, Start: 1.3},
		{Punctuated: "Нет!", Language: "ru", Speaker: &second, Start: 1.6},
		{Punctuated: "Да.", Language: "ru", Speaker: &first, Start: 1.8},
	}
	got := new(turnBuffer).push(r, time.Now())
	if len(got) != 3 || got[0].Text != "Ja, sofort!" || got[1].Start != 1600000 || got[1].Lang != "ru" ||
		got[1].Speaker != "B" || got[2].Speaker != "A" || !got[2].Final {
		t.Fatal(got)
	}
	a.Transcript = "Ja, sofort! Нет! Ещё раз."
	got = new(turnBuffer).push(r, time.Now())
	if len(got) != 1 || got[0].Lang != "" || got[0].Text != a.Transcript {
		t.Fatal("words lost", got)
	}
}

type scriptedResults chan dgResult

func (s scriptedResults) ReadJSON(dest any) error {
	r, ok := <-s
	if !ok {
		return io.EOF
	}
	*dest.(*dgResult) = r
	return nil
}

func TestQuietAndContinuousSpeech(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		src := make(scriptedResults)
		defer close(src)
		defer cancel()
		out := make(chan event, 4)
		go readTurns(ctx, src, out)
		src <- fragment(0, "gleich", "de", true, false)
		if (<-out).Final {
			t.Fatal("premature")
		}
		time.Sleep(quietWait - time.Millisecond)
		if len(out) != 0 {
			t.Fatal("too soon")
		}
		time.Sleep(2 * time.Millisecond)
		synctest.Wait()
		if len(out) != 1 || !(<-out).Final {
			t.Fatal("quiet fallback")
		}
		src <- fragment(2, "noch", "de", true, false)
		<-out
		for i := 1; i < 6; i++ {
			time.Sleep(time.Second)
			src <- fragment(3, "offen", "de", false, false)
			e := <-out
			if e.Final || e.Text != "noch offen" {
				t.Fatal(e)
			}
		}
		time.Sleep(time.Second + time.Millisecond)
		synctest.Wait()
		if len(out) != 2 {
			t.Fatal("continuous speech stalled", len(out))
		}
		if e := <-out; !e.Final || e.Text != "noch" {
			t.Fatal(e)
		}
		if e := <-out; e.Final || e.Text != "offen" {
			t.Fatal("interim lost", e)
		}
		src <- fragment(3, "offen.", "de", true, false)
		<-out
		src <- fragment(4, "", "", true, true)
		if e := <-out; !e.Final || e.Text != "offen." {
			t.Fatal("empty endpoint", e)
		}
	})
}

func TestTwoHoursRapidTurns(t *testing.T) {
	const n = 7200
	var b turnBuffer
	c := newConversation(pairs[0])
	for i := 0; i < n; i++ {
		now := time.Unix(int64(i), 0)
		r := fragment(float64(i), "Ja.", "de", true, true)
		if i%2 != 0 {
			r = fragment(float64(i), "Да.", "ru", true, true)
		}
		es := b.push(r, now)
		if len(es) != 1 || !es[0].Final {
			t.Fatal(i)
		}
		m, err := c.accept(es[0])
		if err != nil || m.Failed || len(c.jobs) != 1 || len(c.segments) > correctionWindow {
			t.Fatal(i, m, err)
		}
		if i >= correctionWindow && (m.Retire == nil || *m.Retire != int64(i-correctionWindow)*1000000) {
			t.Fatal(i, m)
		}
		j := <-c.jobs
		if c.complete(result{j, "ok", nil}).Translation != "ok" {
			t.Fatal(i)
		}
	}
	if m, _ := c.accept(event{Start: 0, Text: "alt", Lang: "de", Final: true}); m.Type != "" {
		t.Fatal("duplicate after eviction")
	}
	if m := c.complete(result{job: job{id: 0, src: "de"}, text: "old"}); m.Type != "" {
		t.Fatal(m)
	}
}

func TestOverloadAndRetry(t *testing.T) {
	c := newConversation(pairs[0])
	for i := 0; i <= cap(c.jobs); i++ {
		m, err := c.accept(event{Start: int64(i), Text: "Hallo", Lang: "de", Final: true})
		if err != nil || m.Failed != (i == cap(c.jobs)) {
			t.Fatal(m, err)
		}
	}
	first := <-c.jobs
	if !c.complete(result{job: first, err: context.DeadlineExceeded}).Failed {
		t.Fatal("failure missing")
	}
	if m, _ := c.choose(first.id, first.src); m.Failed || len(c.jobs) != cap(c.jobs) {
		t.Fatal(m)
	}
}
