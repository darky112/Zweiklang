package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type fakeStream struct {
	events   chan event
	received chan int
	stopped  chan struct{}
}
type fakeSTT chan *fakeStream

func (f fakeSTT) Run(ctx context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	stream := &fakeStream{make(chan event, 16), make(chan int, 1), make(chan struct{})}
	defer close(stream.stopped)
	f <- stream
	out <- event{Ready: true}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case b := <-audio:
			if len(b) == 2*s.rate/50 {
				stream.received <- s.rate
			}
		case e := <-stream.events:
			select {
			case out <- e:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

type fakeMT chan string

func (f fakeMT) Translate(ctx context.Context, src, dst, text string) (string, error) {
	f <- src + "-" + dst + " " + text
	return dst + " " + text, nil
}

type fixture struct {
	server  *httptest.Server
	app     *app
	session *http.Cookie
	stt     fakeSTT
	mt      fakeMT
}

func fixtureFor(t *testing.T) *fixture {
	t.Helper()
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = createUser(db, "test", []byte("fake-password")); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(nil)
	a := newApp(config{"http://" + s.Listener.Addr().String(), "demo", time.Minute, 60}, db)
	stt, mt := make(fakeSTT, 8), make(fakeMT, 16)
	a.stt, a.mt = stt, mt
	s.Config.Handler = a.routes()
	s.Start()
	t.Cleanup(s.Close)
	f := &fixture{s, a, nil, stt, mt}
	r := f.post("/login", "name=test&password=fake-password")
	if r.Code != 303 {
		t.Fatal("login", r.Code)
	}
	f.session = r.Result().Cookies()[0]
	if !f.session.Secure || !f.session.HttpOnly || f.session.SameSite != http.SameSiteStrictMode {
		t.Fatal("cookie flags")
	}
	return f
}
func (f *fixture) post(path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", f.server.URL+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", f.server.URL)
	if f.session != nil {
		r.AddCookie(f.session)
	}
	w := httptest.NewRecorder()
	f.server.Config.Handler.ServeHTTP(w, r)
	return w
}
func TestRejectAmbiguousOrigin(t *testing.T) {
	f := fixtureFor(t)
	for _, path := range []string{"/stream", "/guest", "/logout", "/admin"} {
		method := "GET"
		if path == "/logout" || path == "/admin" {
			method = "POST"
		}
		r := httptest.NewRequest(method, f.server.URL+path, nil)
		r.AddCookie(f.session)
		r.Header.Add("Origin", f.server.URL)
		r.Header.Add("Origin", "https://example.invalid")
		w := httptest.NewRecorder()
		f.server.Config.Handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatal(path, w.Code)
		}
	}
}

func (f *fixture) dial(origin, token string) (*websocket.Conn, *http.Response, error) {
	h := http.Header{}
	if origin != "" {
		h.Set("Origin", origin)
	}
	if token != "" {
		h.Set("Cookie", cookieName+"="+token)
	}
	return websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.server.URL, "http")+"/stream?a=de&b=ru&rate=44100", h)
}
func read(t *testing.T, ws *websocket.Conn, kind string) message {
	t.Helper()
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var m message
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		if m.Type == "alive" {
			continue
		}
		if m.Type != kind {
			t.Fatalf("expected %s, got %s", kind, m.Type)
		}
		return m
	}
}
func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case x := <-ch:
		return x
	case <-time.After(3 * time.Second):
		t.Fatal("timeout")
		var zero T
		return zero
	}
}
func (f *fixture) connect(t *testing.T) (*websocket.Conn, *fakeStream) {
	t.Helper()
	ws, _, err := f.dial(f.server.URL, f.session.Value)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	read(t, ws, "ready")
	return ws, receive(t, f.stt)
}
func TestWebSocketAuthAndLogout(t *testing.T) {
	f := fixtureFor(t)
	reject := func(origin, token string, status int) {
		t.Helper()
		ws, res, err := f.dial(origin, token)
		if ws != nil {
			ws.Close()
		}
		if err == nil || res == nil || res.StatusCode != status {
			t.Fatal("invalid handshake result")
		}
		res.Body.Close()
	}
	reject(f.server.URL, "", 401)
	reject(f.server.URL, strings.Repeat("x", 64), 401)
	reject("", f.session.Value, 403)
	reject("https://example.org", f.session.Value, 403)
	ws, s := f.connect(t)
	if f.post("/logout", "").Code != 303 {
		t.Fatal("logout")
	}
	receive(t, s.stopped)
	ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("socket still open")
	}
	reject(f.server.URL, f.session.Value, 401)
}

func TestLanguageSwitchDuplicatesAndCorrection(t *testing.T) {
	f := fixtureFor(t)
	ws, s := f.connect(t)
	initial := event{Start: 5, Text: "Hallo", Lang: "de"}
	s.events <- initial
	if read(t, ws, "partial").Text != "Hallo" {
		t.Fatal("partial")
	}
	initial.Final = true
	s.events <- initial
	expect := func(id int64, call, want string) {
		t.Helper()
		m := read(t, ws, "segment")
		if m.Translation != "" || m.ID != id {
			t.Fatal(m)
		}
		if got := receive(t, f.mt); got != call {
			t.Fatal(got)
		}
		m = read(t, ws, "segment")
		if m.Translation != want || m.ID != id {
			t.Fatal(m)
		}
	}
	expect(5, "de-ru Hallo", "ru Hallo")
	s.events <- initial
	s.events <- event{Start: 5, Text: "alt"}
	s.events <- event{Start: 15, Text: "Привет", Lang: "ru", Final: true}
	expect(15, "ru-de Привет", "de Привет")
	// Late final belongs before 15. Late interim must not replace the live line.
	s.events <- event{Start: 10, Text: "alt"}
	s.events <- event{Start: 10, Text: "Ja", Lang: "de", Final: true}
	expect(10, "de-ru Ja", "ru Ja")
	s.events <- event{Start: 20, Text: "?", Lang: "en", Final: true}
	if m := read(t, ws, "segment"); m.Lang != "" || m.Translation != "" {
		t.Fatal(m)
	}
	if len(f.mt) != 0 {
		t.Fatal("unknown language translated")
	}
	choose := func(lang string) {
		if err := ws.WriteJSON(control{Type: "choose", Lang: lang, ID: 20}); err != nil {
			t.Fatal(err)
		}
	}
	choose("ru")
	expect(20, "ru-de ?", "de ?")
	choose("de")
	expect(20, "de-ru ?", "ru ?")
	choose("ru")
	if m := read(t, ws, "segment"); m.Translation != "de ?" || len(f.mt) != 0 {
		t.Fatal("cached correction missing")
	}
}

type failOnce struct{ calls int }

func (f *failOnce) Translate(ctx context.Context, src, dst, text string) (string, error) {
	f.calls++
	if f.calls == 1 {
		return "", context.DeadlineExceeded
	}
	return dst + " " + text, nil
}

func TestTranslationTimeoutKeepsStreamAndPermitsExplicitRetry(t *testing.T) {
	f := fixtureFor(t)
	f.app.mt = new(failOnce)
	ws, s := f.connect(t)
	s.events <- event{Start: 0, Text: "Erster", Lang: "de", Final: true}
	read(t, ws, "segment")
	if m := read(t, ws, "segment"); !m.Failed || m.Text != "Erster" {
		t.Fatal(m)
	}
	s.events <- event{Start: 1, Text: "Второй", Lang: "ru", Final: true}
	read(t, ws, "segment")
	if m := read(t, ws, "segment"); m.Failed || m.Translation != "de Второй" {
		t.Fatal(m)
	}
	if err := ws.WriteJSON(control{Type: "choose", Lang: "de"}); err != nil {
		t.Fatal(err)
	}
	read(t, ws, "segment")
	if m := read(t, ws, "segment"); m.Failed || m.Translation != "ru Erster" {
		t.Fatal(m)
	}
}

func TestStopDisconnectReconnectAndFrameLimit(t *testing.T) {
	f := fixtureFor(t)
	for step := 0; step < 4; step++ {
		ws, s := f.connect(t)
		if err := ws.WriteMessage(websocket.BinaryMessage, make([]byte, 1764)); err != nil {
			t.Fatal(err)
		}
		if receive(t, s.received) != 44100 {
			t.Fatal("rate")
		}
		s.events <- event{Start: 0, Text: "Neu", Final: true, Lang: "de"}
		read(t, ws, "segment")
		if read(t, ws, "segment").Translation != "ru Neu" {
			t.Fatal("stale segment")
		}
		switch step {
		case 0:
			ws.WriteJSON(control{Type: "stop"})
		case 1:
			ws.Close()
		case 2:
			ws.WriteMessage(websocket.BinaryMessage, make([]byte, 1765))
		case 3:
			ws.WriteMessage(websocket.BinaryMessage, make([]byte, 4))
		}
		receive(t, s.stopped)
		s.events <- event{Text: "stale", Final: true, Lang: "de"}
		ws.Close()
	}
	var seconds int
	if err := f.app.db.QueryRow("SELECT seconds FROM usage").Scan(&seconds); err != nil || seconds != 20 {
		t.Fatal(seconds, err)
	}
}

func TestLimits(t *testing.T) {
	f := fixtureFor(t)
	f.app.daily = 5
	f.app.duration = 250 * time.Millisecond
	ws, s := f.connect(t)
	receive(t, s.stopped)
	if read(t, ws, "error").Text == "" {
		t.Fatal("missing duration limit")
	}
	next, _, err := f.dial(f.server.URL, f.session.Value)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if !strings.Contains(read(t, next, "error").Text, "Tageslimit") {
		t.Fatal("missing quota")
	}
	for i := 0; i < 5; i++ {
		if f.post("/login", "name=missing&password=no").Code != 401 {
			t.Fatal("login")
		}
	}
	if f.post("/login", "name=missing&password=no").Code != 429 {
		t.Fatal("throttle")
	}
	for _, q := range []string{"a=de&b=en&rate=48000", "a=ru&b=ru&rate=48000", "a=de&b=ru&rate=0", "a=de&b=ru&rate=44101"} {
		if _, ok := parseSpec(&http.Request{URL: &url.URL{RawQuery: q}}); ok {
			t.Fatal("invalid spec accepted")
		}
	}
}
