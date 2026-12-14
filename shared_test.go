package main

import (
	"context"
	"encoding/binary"
	"github.com/gorilla/websocket"
	"net/http"
	"strings"
	"testing"
	"time"
)

type tableFake struct {
	start chan struct{}
	emit  chan event
	audio chan int
}

func (f tableFake) Run(ctx context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.start:
	}
	out <- event{Ready: true}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case b := <-audio:
			if len(b) == 640 {
				select {
				case f.audio <- s.rate:
				default:
				}
			}
		case e := <-f.emit:
			out <- e
		}
	}
}

type packet struct {
	message
	Link   string
	People []participant
}

func takePacket(t *testing.T, ws *websocket.Conn, want string) packet {
	t.Helper()
	ws.SetReadDeadline(time.Now().Add(4 * time.Second))
	for {
		var p packet
		if err := ws.ReadJSON(&p); err != nil {
			t.Fatal(want, err)
		}
		if p.Type == want {
			return p
		}
		if p.Type != "alive" && p.Type != "clock" && p.Type != "roster" {
			t.Fatalf("expected %s, got %s", want, p.Type)
		}
	}
}
func tableDial(t *testing.T, f *fixture, path string) *websocket.Conn {
	t.Helper()
	h := http.Header{"Origin": {f.server.URL}}
	if strings.HasPrefix(path, "/stream") {
		h.Set("Cookie", cookieName+"="+f.session.Value)
	}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.server.URL, "http")+path+"&a=de&b=ru&rate=48000&mode=demo", h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	return ws
}
func TestTableAdmissionAndSharedTranslation(t *testing.T) {
	f := adminFixture(t)
	stt := tableFake{make(chan struct{}), make(chan event, 8), make(chan int, 1)}
	f.app.stt = stt
	host := tableDial(t, f, "/stream?shared=1")
	// Starting the selector before Ready would overflow its 50-frame buffer.
	time.Sleep(1200 * time.Millisecond)
	close(stt.start)
	link := takePacket(t, host, "invite").Link
	if !strings.HasPrefix(link, f.server.URL+"/join#") {
		t.Fatal("invite")
	}
	if takePacket(t, host, "ready").Seconds <= 0 {
		t.Fatal("time")
	}
	select {
	case rate := <-stt.audio:
		if rate != 16000 {
			t.Fatal("wrong rate")
		}
	case <-time.After(time.Second):
		t.Fatal("no frames")
	}
	hello := map[string]any{"Token": strings.Split(link, "#")[1], "Name": "Gast"}
	guest := tableDial(t, f, "/guest?join=1")
	guest.WriteJSON(hello)
	p := takePacket(t, guest, "waiting")
	if len(p.Text) != 4 {
		t.Fatal("code")
	}
	host.WriteJSON(control{Type: "allow", ID: p.ID, Code: "bad"})
	takePacket(t, host, "denied")
	stt.emit <- event{Start: 1, End: 500000, Text: "Vorher", Lang: "de", Final: true}
	takePacket(t, host, "segment")
	takePacket(t, host, "segment")
	host.WriteJSON(control{Type: "allow", ID: p.ID, Code: p.Text})
	takePacket(t, guest, "ready")
	if !strings.Contains(f.getPage("/admin?view=sessions").Body.String(), "Tisch beenden") {
		t.Fatal("admin table")
	}
	host.WriteJSON(control{Type: "choose", ID: 1, Lang: "ru"})
	takePacket(t, host, "segment")
	takePacket(t, host, "segment")
	stt.emit <- event{Start: 12000000, End: 13000000, Text: "Hallo", Lang: "de", Final: true}
	stt.emit <- event{Start: 12100000, End: 13000000, Text: "HALLO!", Lang: "de", Final: true}
	for _, ws := range []*websocket.Conn{host, guest} {
		var got int
		dismissed := false
		for got < 2 || !dismissed {
			var m packet
			ws.SetReadDeadline(time.Now().Add(2 * time.Second))
			if err := ws.ReadJSON(&m); err != nil {
				t.Fatal(err)
			}
			if m.Type == "dismiss" {
				if dismissed || m.ID != 12100000 {
					t.Fatal("wrong duplicate")
				}
				dismissed = true
			}
			if m.Type == "segment" {
				got++
				if m.Text != "Hallo" || got == 2 && m.Translation != "ru Hallo" {
					t.Fatal("leak or duplicate")
				}
			}
		}
	}
	if len(f.mt) != 3 {
		t.Fatal("translation count", len(f.mt))
	}
	host.WriteJSON(control{Type: "lock"})
	if takePacket(t, host, "invite").Link != "" {
		t.Fatal("lock")
	}
	blocked := tableDial(t, f, "/guest?join=1")
	blocked.WriteJSON(hello)
	takePacket(t, blocked, "error")
	f.change(t, "action=stop&id=1", 303)
	takePacket(t, guest, "ended")
}

func TestTableCheckAndRotation(t *testing.T) {
	f := fixtureFor(t)
	host := tableDial(t, f, "/stream?shared=1&check=1&noise=off")
	link := takePacket(t, host, "invite").Link
	takePacket(t, host, "ready")
	if !strings.Contains(link, "#test-off-") || len(f.stt) != 0 {
		t.Fatal("check used provider")
	}
	host.WriteJSON(control{Type: "lock"})
	takePacket(t, host, "invite")
	host.WriteJSON(control{Type: "unlock"})
	if takePacket(t, host, "invite").Link == link {
		t.Fatal("reused token")
	}
	guest := tableDial(t, f, "/guest?join=1")
	guest.WriteJSON(map[string]any{"Token": strings.Split(link, "#")[1], "Name": "Gast"})
	takePacket(t, guest, "error")
}

func TestResetKeepsStats(t *testing.T) {
	f := adminFixture(t)
	if _, ok := f.app.reserve(1, 5, 1); !ok {
		t.Fatal("reserve")
	}
	if _, ok := f.app.reserve(1, 5, 1); ok {
		t.Fatal("quota bypass")
	}
	f.change(t, "action=reset&id=1&confirm=wrong", 400)
	if _, ok := f.app.reserve(1, 5, 1); ok {
		t.Fatal("password bypass")
	}
	f.change(t, "action=reset&id=1&confirm=fake-password", 303)
	if _, ok := f.app.reserve(1, 5, 1); !ok {
		t.Fatal("reset")
	}
	mt := usageTranslator{f.mt, f.app.db, 1}
	mt.Translate(context.Background(), "ru", "de", "Да")
	v := adminView{Page: "usage"}
	if err := f.app.overview(&v, 1, digest(f.session.Value)); err != nil || v.Audio != 10 || v.Today != 10 || v.Chars != 2 || v.Users[0].Consumed != 5 {
		t.Fatal("counts", err)
	}
}

func testSeat(id int, amplitude int16) *seat {
	p := &seat{id: id, approved: true}
	p.frames = make(chan []byte, 10)
	b := make([]byte, 1920)
	for i := 0; i < len(b); i += 2 {
		if i%48 == 0 {
			amplitude = -amplitude
		}
		binary.LittleEndian.PutUint16(b[i:], uint16(amplitude))
	}
	for range 9 {
		p.frames <- b
	}
	return p
}
func TestSwitchAndMute(t *testing.T) {
	a, b := testSeat(1, 3000), testSeat(2, 1000)
	seats := []*seat{a, b}
	var selector micSelector
	if len(selector.next(seats)) != 640 || selector.active != 1 {
		t.Fatal("wrong source")
	}
	a.frames = nil
	if selector.next(seats)[1] == 0 || selector.active != 2 {
		t.Fatal("gap at failover")
	}
	r := sharedRoom{seats: seats}
	r.setMute(b, true)
	if string(selector.next(seats)) != string(make([]byte, 640)) || len(b.frames) != 0 {
		t.Fatal("audio after mute")
	}
}

func TestSameWordsAtDifferentTimes(t *testing.T) {
	c := newConversation(pairs[0])
	c.shared = true
	for _, start := range []int64{0, 80000, 1000000, 2000000} {
		c.accept(event{Start: start, End: start + 900000, Text: "Ja", Lang: "de", Final: true})
	}
	if len(c.jobs) != 3 {
		t.Fatal("repetition lost or duplicate")
	}
}

func BenchmarkFourPhones(b *testing.B) {
	seats := []*seat{testSeat(1, 1000), testSeat(2, 500), testSeat(3, 400), testSeat(4, 300)}
	sample := <-seats[0].frames
	var selector micSelector
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, p := range seats {
			if len(p.frames) < 5 {
				p.frames <- sample
			}
		}
		selector.next(seats)
	}
}

func TestSharedShiftedFinalBeforeMerge(t *testing.T) {
	var b turnBuffer
	one := fragment(1, "Hallo", "de", true, false)
	one.Duration = 1
	b.push(one, time.Now())
	one.Start = 1.09
	one.SpeechFinal = true
	out := b.push(one, time.Now())
	if len(out) != 1 || out[0].Text != "Hallo" || !out[0].Final {
		t.Fatal("duplicate inside turn")
	}
}

func TestSelectorSustainedVoiceAndDelayedCopy(t *testing.T) {
	a, b := testSeat(1, 3000), testSeat(2, 400)
	for i := range a.envelope {
		a.envelope[i] = float64(i * i % 13)
	}
	copy(b.envelope[4:], a.envelope[:28])
	if !delayedCopy(a, b) {
		t.Fatal("delayed voice not detected")
	}
	var selector micSelector
	frame := <-a.frames
	for range 600 {
		a.frames <- frame
		selector.next([]*seat{a})
		if selector.active != 1 {
			t.Fatal("long voice cut off")
		}
	}
}
