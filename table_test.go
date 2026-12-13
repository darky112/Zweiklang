package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/url"
	"testing"
	"time"
)

func TestTableConcurrentTracks(t *testing.T) {
	dg := deepgram{multichannel: true}
	u, err := url.Parse(dg.endpoint(streamSpec{pairs[0], 16000}))
	if err != nil || u.Host != "api.eu.deepgram.com" || u.Query().Get("channels") != "4" ||
		u.Query().Get("multichannel") != "true" || u.Query().Has("diarize_model") || u.Query().Get("mip_opt_out") != "true" {
		t.Fatal("table endpoint")
	}
	var r dgResult
	if err = json.Unmarshal([]byte(`{"type":"Results","start":1,"channel_index":[2,4],"channel":{"alternatives":[{"transcript":"Beitrag","languages":["de"]}]}}`), &r); err != nil {
		t.Fatal(err)
	}
	c := newConversation(pairs[0])
	ids := map[int64]bool{}
	for _, track := range []int{2, 0, 1} {
		r.Index[0] = track
		if track == 0 {
			r.Channel.Alternatives[0].Languages = []string{"ru"}
		} else {
			r.Channel.Alternatives[0].Languages = []string{"de"}
		}
		e, err := dg.parse(r)
		if err != nil || e.Track != track+1 || e.Speaker != string(rune('A'+track)) {
			t.Fatal(e)
		}
		m, err := c.accept(e)
		if err != nil || m.Type != "partial" || m.Track != track+1 || ids[m.ID] {
			t.Fatal(m)
		}
		ids[m.ID] = true
		e.Final = true
		final, err := c.accept(e)
		if err != nil || m.ID != final.ID || final.Track != m.Track || final.Target != pairs[0].other(e.Lang) {
			t.Fatal(final)
		}
		if duplicate, _ := c.accept(e); duplicate.Type != "" {
			t.Fatal("duplicate")
		}
	}
	if len(c.jobs) != 3 || len(c.segments) != 3 {
		t.Fatal("concurrent contributions dropped")
	}
	jobs := []job{<-c.jobs, <-c.jobs, <-c.jobs}
	for i := len(jobs) - 1; i >= 0; i-- {
		m := c.complete(result{jobs[i], "ok", nil})
		if !ids[m.ID] || m.Speaker != string(rune('A'+m.Track-1)) {
			t.Fatal(m)
		}
	}
	r.Index = nil
	if _, err := dg.parse(r); err == nil {
		t.Fatal("missing channel accepted")
	}
}

type captureTrack chan []byte

func (ch captureTrack) Run(ctx context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	if s.rate != 16000 {
		return providerFailure
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case block := <-audio:
		ch <- block
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestTableNeverSendsOriginal(t *testing.T) {
	for _, fail := range []bool{false, true} {
		client, worker := net.Pipe()
		captured := make(captureTrack, 1)
		stt := tableTranscriber{captured, func(context.Context) (net.Conn, error) { return client, nil }}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		audio := make(chan []byte, 40)
		frame := bytes.Repeat([]byte{1, 2}, 882)
		for range 40 {
			audio <- frame
		}
		done := make(chan error, 1)
		go func() { done <- stt.Run(ctx, streamSpec{pairs[0], 44100}, audio, make(chan event, 1)) }()
		worker.SetDeadline(time.Now().Add(2 * time.Second))
		var rate uint32
		if binary.Read(worker, binary.LittleEndian, &rate) != nil || rate != 44100 {
			t.Fatal(rate)
		}
		if _, err := worker.Write([]byte("ZK04")); err != nil {
			t.Fatal(err)
		}
		block := make([]byte, len(frame)*40)
		if _, err := io.ReadFull(worker, block); err != nil || !bytes.Equal(block, bytes.Repeat(frame, 40)) {
			t.Fatal("wrong input")
		}
		if fail {
			worker.Close()
			if receive(t, done) != errSeparator || len(captured) > 0 {
				t.Fatal("mixed audio leaked")
			}
		} else {
			separated := bytes.Repeat([]byte{1, 0, 2, 0, 3, 0, 0, 0}, 12800)
			if _, err := worker.Write(separated); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(receive(t, captured), separated) {
				t.Fatal("incorrect separated data")
			}
			cancel()
			receive(t, done)
			worker.Close()
		}
		cancel()
	}
}
