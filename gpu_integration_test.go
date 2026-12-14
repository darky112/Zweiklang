package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestT4Budget(t *testing.T) {
	f := adminFixture(t)
	t.Setenv("MODAL_MONTHLY_MINUTES", "1")
	day := "2026-12-01"
	for i := range 12 {
		left, ok := f.app.reserveStream(1, 120, 4, true, day)
		if !ok || left != 60-i*5 {
			t.Fatal(left, ok)
		}
	}
	if left, ok := f.app.reserveStream(1, 120, 4, true, "2026-12-02"); ok || left != -1 {
		t.Fatal("daily reset bypass")
	}
	// Rejected GPU attempts must not consume daily quota or inflate cost totals.
	if left, ok := f.app.reserveStream(1, 120, 1, false, "2026-12-02"); !ok || left != 120 {
		t.Fatal("ordinary live blocked")
	}
	if left, ok := f.app.reserveStream(1, 120, 4, true, "2027-01-01"); !ok || left != 60 {
		t.Fatal("monthly reset")
	}
	t.Setenv("MODAL_MONTHLY_MINUTES", "invalid")
	if _, ok := f.app.reserveStream(1, 120, 4, true, "2027-02-01"); ok {
		t.Fatal("bad limit accepted")
	}
}

func TestT4GateBeforeExternalCall(t *testing.T) {
	f := adminFixture(t)
	f.app.mode = "live"
	t.Setenv("MODAL_MONTHLY_MINUTES", "0")
	t.Setenv("MODAL_ENABLE", "1")
	t.Setenv("MODAL_HOST", "local-test--fake.modal.run")
	t.Setenv("MODAL_PROXY_KEY", "fake-id")
	t.Setenv("MODAL_PROXY_SECRET", "fake-test-only")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	h := http.Header{"Origin": {f.server.URL}, "Cookie": {cookieName + "=" + f.session.Value}}
	for _, busy := range []bool{true, false} {
		f.app.mu.Lock()
		f.app.gpuBusy = busy
		f.app.mu.Unlock()
		ws, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(f.server.URL, "http")+"/stream?a=de&b=ru&mode=live&gpu=1&rate=48000", h)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.Close()
		want := "Monatslimit"
		if busy {
			want = "bereits"
		}
		if p := takePacket(t, ws, "error"); !strings.Contains(p.Text, want) {
			t.Fatal("wrong GPU check", p.Text)
		}
	}
	if !strings.Contains(f.getPage("/admin?view=services").Body.String(), "lokale GPU-Limit") {
		t.Fatal("admin budget missing")
	}
}

type fakeRecognizer chan []byte

func (r fakeRecognizer) Run(ctx context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	if s.rate != 16000 {
		return providerFailure
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case block := <-audio:
			select {
			case r <- block:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// Exercise the real Go WebSocket client, the Python ASGI handler, resampling,
// track alignment and the probe. No configured endpoint or credentials are read.
func TestT4Loopback(t *testing.T) {
	if os.Getenv("T4_LOOPBACK") != "1" {
		t.Skip("set T4_LOOPBACK=1 for the local Python worker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python", "-B", "separator/loopback_test_server.py")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	var port int
	if _, err = fmt.Fscan(bufio.NewReader(stdout), &port); err != nil || port <= 0 || port > 65535 {
		t.Fatal("local worker startup", err)
	}
	connect := func() *websocket.Conn {
		ws, _, err := websocket.DefaultDialer.DialContext(ctx, fmt.Sprintf("ws://127.0.0.1:%d/separate?device=1", port), nil)
		if err != nil {
			t.Fatal(err)
		}
		return ws
	}
	probe := connect()
	defer probe.Close()
	if _, err := probeModal(probe); err != nil {
		t.Fatal("probe", err)
	}
	for _, rate := range []int{16000, 44100, 48000} {
		ws := connect()
		stream, stop := context.WithCancel(ctx)
		audio := make(chan []byte, 2*hop)
		for range 2 * hop {
			audio <- make([]byte, 2*rate/50)
		}
		got := make(fakeRecognizer, 2)
		done := make(chan error, 1)
		device := make(chan string, 1)
		go func() {
			done <- runModal(stream, ws, got, streamSpec{pairs[0], rate}, audio, make(chan event, 1), func(name string) { device <- name }, &guidedFilter{})
		}()
		if receive(t, device) != "NVIDIA L4" {
			t.Fatal("device")
		}
		var first []byte
		for range 2 {
			var block []byte
			select {
			case block = <-got:
			case err := <-done:
				stop()
				t.Fatal("worker", err)
			case <-ctx.Done():
				stop()
				t.Fatal("timeout")
			}
			if len(block) != outputSize {
				stop()
				t.Fatal("frame size")
			}
			// Source order changes between calls, but the output tracks must not.
			var nonzero [4]int
			for i := 0; i < len(block); i += 2 {
				if binary.LittleEndian.Uint16(block[i:]) != 0 {
					nonzero[i/2%4]++
				}
			}
			if nonzero[0] == 0 || nonzero[1] == 0 || nonzero[2] == 0 || nonzero[3] != 0 {
				stop()
				t.Fatal("wrong channels", nonzero)
			}
			if first != nil && !bytes.Equal(first, block) {
				stop()
				t.Fatal("unstable channel order")
			}
			first = block
		}
		stop()
		if err := receive(t, done); err != context.Canceled {
			t.Fatal(err)
		}
	}
}
