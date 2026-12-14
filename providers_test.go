package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestProviderCancelDuringUpgrade(t *testing.T) {
	waiting, closed, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(waiting)
		select {
		case <-r.Context().Done():
			close(closed)
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := dialProvider(ctx, 240*time.Second, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
		done <- err
	}()
	receive(t, waiting)
	cancel()
	if err := receive(t, done); err != context.Canceled {
		t.Fatal(err)
	}
	receive(t, closed)
}

func TestProviderUpgrade(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/busy" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, b, err := ws.ReadMessage(); err == nil {
			ws.WriteMessage(websocket.BinaryMessage, b)
		}
	}))
	defer server.Close()
	addr := "ws" + strings.TrimPrefix(server.URL, "http")
	if ws, code, err := dialProvider(t.Context(), time.Second, addr+"/busy", nil); err == nil || code != 429 || ws != nil {
		t.Fatal("provider status lost", code, err)
	}
	ws, _, err := dialProvider(t.Context(), time.Second, addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := ws.WriteMessage(websocket.BinaryMessage, []byte{42}); err != nil {
		t.Fatal(err)
	}
	if _, b, err := ws.ReadMessage(); err != nil || len(b) != 1 || b[0] != 42 {
		t.Fatal("connection not usable after handshake", err)
	}
}

func TestDeepgramContract(t *testing.T) {
	u, err := url.Parse((deepgram{}).endpoint(streamSpec{pairs[0], 48000}))
	if err != nil || u.Scheme != "wss" || u.Host != "api.eu.deepgram.com" || u.Path != "/v1/listen" {
		t.Fatal("endpoint")
	}
	q := u.Query()
	for k, v := range map[string]string{"model": "nova-3", "language": "multi", "sample_rate": "48000", "channels": "1", "encoding": "linear16", "mip_opt_out": "true", "interim_results": "true"} {
		if q.Get(k) != v {
			t.Fatal(k)
		}
	}
	if !reflect.DeepEqual(q["language_hint"], []string{"de", "ru"}) {
		t.Fatal("hints")
	}
	for _, tc := range []struct{ alt, lang, speaker string }{
		{`"languages":["de"],"words":[{"speaker":0,"language":"de"},{"speaker":0}]`, "de", "A"},
		{`"words":[{"speaker":1,"language":"ru"}]`, "ru", "B"},
		{`"words":[{"speaker":1,"language":"ru"},{"speaker":0,"language":"de"}]`, "", ""},
		{`"languages":["de","ru"]`, "", ""},
		{`"languages_hinted":["de","ru"]`, "", ""},
		{`"languages":["fr"]`, "fr", ""},
	} {
		var r dgResult
		if err := json.Unmarshal([]byte(`{"type":"Results","start":0.725,"is_final":true,"channel":{"alternatives":[{"transcript":"x",`+tc.alt+`}]}}`), &r); err != nil {
			t.Fatal(err)
		}
		e := r.parse()
		if e.Start != 725000 || !e.Final || e.Text != "x" || e.Lang != tc.lang || e.Speaker != tc.speaker {
			t.Fatal(e)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (rt roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }
func TestGoogleContract(t *testing.T) {
	const parent = "projects/example/locations/europe-west1"
	calls := 0
	client := &http.Client{CheckRedirect: noRedirect, Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "POST" || req.URL.String() != "https://translate-eu.googleapis.com/v3/"+parent+":translateText" {
			t.Fatal("wrong endpoint")
		}
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(body, map[string]any{"sourceLanguageCode": "de", "targetLanguageCode": "ru", "contents": []any{"Hallo"}, "mimeType": "text/plain", "model": parent + "/models/general/nmt"}) {
			t.Fatal(body)
		}
		if calls == 2 {
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://example.org/"}}, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"translations":[{"translatedText":"Привет"}]}`))}, nil
	})}
	g := google{parent, client}
	if text, err := g.Translate(context.Background(), "de", "ru", "Hallo"); err != nil || text != "Привет" {
		t.Fatal(text, err)
	}
	if _, err := g.Translate(context.Background(), "de", "ru", "Hallo"); err == nil || calls != 2 {
		t.Fatal("followed redirect")
	}
}

func TestOldTranslationCannotOverwriteCorrection(t *testing.T) {
	c := newConversation(pairs[0])
	c.accept(event{Text: "X", Lang: "de", Final: true})
	c.choose(0, "ru")
	previous, updated := <-c.jobs, <-c.jobs
	if m := c.complete(result{updated, "new", nil}); m.Translation != "new" {
		t.Fatal(m)
	}
	if m := c.complete(result{previous, "old", nil}); m.Type != "" {
		t.Fatal("stale update")
	}
}

func TestLiveConfigurationFailsClosed(t *testing.T) {
	t.Setenv("MODE", "live")
	for _, origin := range []string{"http://localhost:8080", "http://example.org", "https://example.org/", "https://example.org/path"} {
		t.Setenv("ORIGIN", origin)
		if _, err := configuration(); err == nil {
			t.Fatal("unsafe origin")
		}
	}
	if _, err := googleClient("", "example"); err == nil {
		t.Fatal("missing credentials")
	}
}
