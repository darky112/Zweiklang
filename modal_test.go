package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestModalFailure(t *testing.T) {
	for code, want := range map[int]string{401: "Proxy-Token", 403: "Proxy-Token", 404: "Deployment", 429: "begrenzt", 503: "Container", 504: "Zeitüberschreitung", 0: "Netzwerk"} {
		msg := modalFailure(code, fmt.Errorf("private-token")).Error()
		if !strings.Contains(msg, want) || strings.Contains(msg, "private-token") {
			t.Fatal(code, msg)
		}
	}
	if !strings.Contains(modalFailure(0, context.DeadlineExceeded).Error(), "Zeitüberschreitung") {
		t.Fatal("timeout")
	}
}

func TestModalExplicitAdminOnly(t *testing.T) {
	for _, key := range []string{"MODAL_ENABLE", "MODAL_HOST", "MODAL_PROXY_KEY", "MODAL_PROXY_SECRET"} {
		t.Setenv(key, "")
	}
	if modalEnabled() {
		t.Fatal("enabled by default")
	}
	t.Setenv("MODAL_ENABLE", "1")
	t.Setenv("MODAL_PROXY_KEY", "fake-id")
	t.Setenv("MODAL_PROXY_SECRET", "fake-test-only")
	for _, host := range []string{"evil.test", "wrong.modal.run/", "x.modal.run@other.test", "https://wrong.modal.run", "x.modal.run:444", "x.modal.run.evil.test",
		"test.us-east.modal.run", "test.eu-west.modal.run.evil.test", "test.eu-west.modal.run/separate", "test.eu-west.modal.run:444"} {
		t.Setenv("MODAL_HOST", host)
		if modalEnabled() {
			t.Fatal("untrusted host")
		}
	}
	for _, host := range []string{"testing--example.modal.run", "testing--zweiklang-t4-separate.eu-west.modal.run"} {
		t.Setenv("MODAL_HOST", host)
		if c, ok := modalConfig(); !ok || c.host != host || !modalEnabled() {
			t.Fatalf("configuration failed for %s", host)
		}
	}
	f := fixtureFor(t)
	f.app.mode = "live"
	if strings.Contains(f.getPage("/").Body.String(), "Modal GPU") {
		t.Fatal("non-admin offered GPU")
	}
	// Use the ordinary authenticated socket endpoint with explicit GPU request.
	url := "ws" + strings.TrimPrefix(f.server.URL, "http") + "/stream?a=de&b=ru&mode=live&gpu=1&rate=48000"
	ws, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": {f.server.URL}, "Cookie": {cookieName + "=" + f.session.Value}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if p := takePacket(t, ws, "error"); !strings.Contains(p.Text, "nicht freigegeben") {
		t.Fatal("access")
	}
	a := adminFixture(t)
	a.app.mode = "live"
	html := a.getPage("/").Body.String()
	if !strings.Contains(html, "Modal GPU") || !strings.Contains(html, `id="compute"`) || strings.Contains(html, "fake-test-only") || strings.Contains(html, "example.modal.run") {
		t.Fatal("admin display")
	}
}

func TestModalBinaryTransport(t *testing.T) {
	for _, bad := range []bool{false, true} {
		t.Run(map[bool]string{true: "short response", false: "four channels"}[bad], func(t *testing.T) {
			separated := bytes.Repeat([]byte{1, 0, 2, 0, 3, 0, 4, 0}, 12800)
			incoming := bytes.Repeat([]byte{5, 0}, 38400)
			upgrade := websocket.Upgrader{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ws, err := upgrade.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer ws.Close()
				ws.SetReadDeadline(time.Now().Add(3 * time.Second))
				_, b, err := ws.ReadMessage()
				if err != nil || len(b) != 8 || string(b[:4]) != "ZK05" || binary.LittleEndian.Uint32(b[4:]) != 48000 {
					t.Error("wrong handshake")
					return
				}
				ws.WriteMessage(websocket.BinaryMessage, []byte("ZK05"))
				kind, raw, err := ws.ReadMessage()
				if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(raw, incoming) {
					t.Error("wrong PCM")
					return
				}
				if bad {
					ws.WriteMessage(websocket.BinaryMessage, incoming)
					return
				}
				ws.WriteMessage(websocket.BinaryMessage, separated)
				ws.ReadMessage()
			}))
			defer server.Close()
			ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			audio := make(chan []byte, 40)
			for range 40 {
				audio <- incoming[:1920]
			}
			got := make(captureTrack, 1)
			done := make(chan error, 1)
			go func() {
				done <- runModal(ctx, ws, got, streamSpec{pairs[0], 48000}, audio, make(chan event, 1), nil, nil)
			}()
			if bad {
				if receive(t, done) != errSeparator || len(got) > 0 {
					t.Fatal("invalid reply forwarded")
				}
			} else {
				if !bytes.Equal(receive(t, got), separated) {
					t.Fatal("wrong output")
				}
				cancel()
				if receive(t, done) != context.Canceled {
					t.Fatal("cancellation")
				}
			}
		})
	}
}
