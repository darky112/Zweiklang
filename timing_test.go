package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWordTimesAndSource(t *testing.T) {
	var clock frameClock
	base := time.Now()
	for i := 1; i <= 100; i++ {
		id, name := 1, "Anna"
		if i > 50 {
			id, name = 2, "Mila"
		}
		clock.mark(base.Add(time.Duration(i)*20*time.Millisecond), id, name)
	}
	r := fragment(0, "Ja Да", "de", true, true)
	r.Duration = 2
	r.Channel.Alternatives[0].Words = []dgWord{
		{Start: 0.1, End: 0.8, Word: "Ja", Language: "de"},
		{Start: 1.1, End: 1.7, Word: "Да", Language: "ru"},
	}
	parts := r.parts(r.parse())
	if len(parts) != 2 {
		t.Fatal(parts)
	}
	for i, want := range []string{"Anna", "Mila"} {
		at, name := clock.lookup(parts[i])
		if name != want || at.Sub(base).Microseconds() != parts[i].wordEnd {
			t.Fatal(name, at.Sub(base))
		}
	}
	// Output time 1.2 s represents input time 0.8 s, on the previous mic.
	at, name := clock.lookup(event{Track: 3, Start: 500000, wordEnd: 1200000})
	if at.Sub(base) != 800*time.Millisecond || name != "Anna" {
		t.Fatal("lookahead", name, at.Sub(base))
	}
	if _, name = clock.lookup(event{wordEnd: 2000000}); name != "" {
		t.Fatal("ambiguous attribution")
	}
	for range len(clock.ring) {
		clock.mark(base, 1, "Anna")
	}
	if at, _ = clock.lookup(parts[0]); !at.IsZero() {
		t.Fatal("reused expired frame")
	}
}

func TestSeparatedGuestCutoff(t *testing.T) {
	p := &seat{id: 2, code: "1234", expires: time.Now().Add(time.Minute), send: make(chan any, 4)}
	room := sharedRoom{gpu: true, elapsed: 1000000, seats: []*seat{{id: 1, approved: true}, p}}
	room.manage(control{Type: "allow", ID: 2, Code: "1234"})
	if !p.approved {
		t.Fatal("not approved")
	}
	<-p.send
	room.publish(message{Type: "segment", ID: 1300000*8 + 1})
	room.publish(message{Type: "segment", ID: 1400000*8 + 1})
	if len(p.send) != 1 || (<-p.send).(message).ID != 1400000*8+1 {
		t.Fatal("wrong cutoff")
	}
}

func TestLatencyStats(t *testing.T) {
	base := time.Now()
	var m measurement
	success := message{Lang: "de", Translation: "ok"}
	for _, ms := range []int{3001, 3000, 200, 600, 1000, 400, 800, 1200, 1600} {
		s := &segment{event: event{Lang: "de"}, origin: base}
		m.Total++
		m.observe(s, message{Lang: "de"}, base)
		m.observe(s, success, base.Add(time.Duration(ms)*time.Millisecond))
		m.observe(s, success, base)
	}
	m.Total++
	s := &segment{origin: base}
	m.observe(s, message{}, base)
	m.observe(s, success, base)
	p := m.summary()
	if p.Median != 1100 || p.P90 != 3001 || p.Average != 1311 || p.Fast != 8 || p.Failed != 1 || p.Percent() != 80 {
		t.Fatal(p)
	}
	m.Total += 3
	m.observe(&segment{event: event{Lang: "de"}}, success, base)
	s = &segment{event: event{Lang: "de"}, origin: base}
	m.observe(s, message{Lang: "de", Failed: true}, base)
	m.observe(s, success, base)
	p = m.summary()
	if p.P90 != -1 || p.Average != 1311 || p.Unknown != 1 || p.Failed != 3 {
		t.Fatal(p)
	}
}

func TestReportAfterLiveStop(t *testing.T) {
	f := adminFixture(t)
	f.app.mode = "live"
	h := http.Header{"Origin": {f.server.URL}, "Cookie": {cookieName + "=" + f.session.Value}}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.server.URL, "http")+"/stream?a=de&b=ru&mode=live&rate=16000", h)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	takePacket(t, ws, "ready")
	stt := receive(t, f.stt)
	ws.WriteMessage(websocket.BinaryMessage, make([]byte, 640))
	receive(t, stt.received)
	stt.events <- event{Start: 0, wordEnd: 20000, Text: "private example", Lang: "de", Final: true}
	takePacket(t, ws, "segment")
	takePacket(t, ws, "segment")
	stt.events <- event{Start: 25000, Text: "?", Final: true}
	p := takePacket(t, ws, "segment").Report
	if p == nil || p.Total != 2 || p.Failed != 1 || p.Fast != 1 || p.P90 != -1 {
		t.Fatalf("unexpected report before stop: %+v", p)
	}
	ws.WriteJSON(control{Type: "stop"})
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err = ws.ReadMessage(); err == nil {
		t.Fatal("socket still open")
	}
	body := f.getPage("/admin?view=usage").Body.String()
	if strings.Contains(body, "private example") || !strings.Contains(body, "2 Abschnitte") || !strings.Contains(body, "1 fehlgeschlagen") || !strings.Contains(body, "50.0 %") {
		t.Fatal("report missing or disclosed text")
	}
	for range 22 {
		m := measurement{performance: performance{Total: 1}}
		if err := m.save(f.app.db); err != nil {
			t.Fatal(err)
		}
	}
	var v adminView
	if err := v.loadPerformance(f.app.db); err != nil || len(v.Reports) != 20 {
		t.Fatal("retention", err)
	}
}

func TestSharedLiveSourceFollowsTranslation(t *testing.T) {
	f := fixtureFor(t)
	f.app.mode = "live"
	stt := tableFake{make(chan struct{}), make(chan event, 4), make(chan int, 1)}
	close(stt.start)
	f.app.stt = stt
	h := http.Header{"Origin": {f.server.URL}, "Cookie": {cookieName + "=" + f.session.Value}}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.server.URL, "http")+"/stream?a=de&b=ru&mode=live&shared=1&rate=48000", h)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	invite := takePacket(t, ws, "invite")
	raw, ok := f.app.invites.Load(strings.Split(invite.Link, "#")[1])
	if !ok {
		t.Fatal("missing room")
	}
	room := raw.(*sharedRoom)
	takePacket(t, ws, "ready")
	ws.WriteJSON(control{Type: "host", Name: "Anna"})
	for {
		roster := takePacket(t, ws, "roster")
		if roster.People[0].Name == "Anna" {
			break
		}
	}
	seat := testSeat(1, 3000)
	// Capture the offset of a selected frame, then wait for a different source.
	frame := <-seat.frames
	var end int64
	for range 50 {
		if err := ws.WriteMessage(websocket.BinaryMessage, frame); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		room.mu.Lock()
		if room.active == 1 {
			end = room.elapsed
		}
		room.mu.Unlock()
		if end > 0 {
			break
		}
	}
	if end == 0 {
		t.Fatal("no active microphone")
	}
	ws.WriteJSON(control{Type: "mute"})
	for !takePacket(t, ws, "roster").People[0].Muted {
	}
	stt.emit <- event{Start: end - frameUS, wordStart: end - frameUS, wordEnd: end, End: end, Text: "Hallo", Lang: "de", Final: true}
	for range 2 {
		if p := takePacket(t, ws, "segment"); p.Microphone != "Anna" {
			t.Fatal("missing source", p.Microphone)
		}
	}
	// Wait for the stream's deferred database write before closing the fixture.
	if err := ws.WriteJSON(control{Type: "stop"}); err != nil {
		t.Fatal(err)
	}
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if _, _, err := ws.ReadMessage(); err != nil {
			break
		}
	}
	var view adminView
	if err := view.loadPerformance(f.app.db); err != nil || len(view.Reports) != 1 || view.Reports[0].Fast != 1 {
		t.Fatal("table report missing or incorrect", err, view.Reports)
	}
}

func TestPauseProfiles(t *testing.T) {
	f := adminFixture(t)
	const save = "action=settings&mode=demo&minutes=60&daily=120&pause_ms="
	f.change(t, save+"99", 400)
	for _, pause := range []int{1200, 800, 400, 0} {
		f.change(t, save+strconv.Itoa(pause), 303)
		if err := f.app.loadSettings(); err != nil || f.app.pauseMS != pause {
			t.Fatal("profile", err)
		}
		for _, multi := range []bool{false, true} {
			u, err := url.Parse((deepgram{pauseMS: pause, multichannel: multi}).endpoint(streamSpec{pairs[0], 16000}))
			want := pause
			if want == 0 {
				want = 800
				if multi {
					want = 300
				}
			}
			if err != nil || u.Query().Get("endpointing") != strconv.Itoa(want) {
				t.Fatal(u, err)
			}
		}
	}
}
