package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"time"

	"github.com/gorilla/websocket"
)

// No request or database field may choose where the proxy token goes.
var modalHostname = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,61}[a-z0-9](\.eu-west)?\.modal\.run$`)

type modalSettings struct{ host, key, secret string }

func modalConfig() (modalSettings, bool) {
	c := modalSettings{os.Getenv("MODAL_HOST"), os.Getenv("MODAL_PROXY_KEY"), os.Getenv("MODAL_PROXY_SECRET")}
	return c, modalHostname.MatchString(c.host) && c.key != "" && c.secret != ""
}
func modalEnabled() bool {
	_, ok := modalConfig()
	return ok && os.Getenv("MODAL_ENABLE") == "1"
}

type modalTranscriber struct {
	config modalSettings
	next   Transcriber
}

func (c modalSettings) connect(ctx context.Context) (*websocket.Conn, error) {
	d := websocket.Dialer{HandshakeTimeout: 105 * time.Second}
	headers := http.Header{}
	headers.Set("Modal-Key", c.key)
	headers.Set("Modal-Secret", c.secret)
	ws, resp, err := d.DialContext(ctx, "wss://"+c.host+"/separate", headers)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		return nil, errSeparator
	}
	return ws, nil
}

func modalExchange(ws *websocket.Conn, b []byte, size int, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	ws.SetWriteDeadline(deadline)
	ws.SetReadDeadline(deadline)
	ws.SetReadLimit(int64(size))
	if ws.WriteMessage(websocket.BinaryMessage, b) != nil {
		return nil, errSeparator
	}
	kind, reply, err := ws.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || len(reply) != size {
		return nil, errSeparator
	}
	return reply, nil
}

func (t modalTranscriber) Run(parent context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	ws, err := t.config.connect(parent)
	if err != nil {
		return errSeparator
	}
	return runModal(parent, ws, t.next, s, audio, out)
}

func runModal(parent context.Context, ws *websocket.Conn, next Transcriber, s streamSpec, audio <-chan []byte, out chan<- event) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	hello := binary.LittleEndian.AppendUint32([]byte("ZK05"), uint32(s.rate))
	ack, err := modalExchange(ws, hello, 4, 10*time.Second)
	if err != nil || string(ack) != "ZK05" {
		return errSeparator
	}
	return runBlocks(ctx, s, audio, out, next, func(block []byte) ([]byte, error) {
		return modalExchange(ws, block, outputSize, 1500*time.Millisecond)
	})
}

// Explicit CLI only. No user audio, account database or other API calls.
func checkModal() error {
	cfg, ok := modalConfig()
	if !ok {
		return errors.New("Modal-Host und Proxy-Zugang fehlen oder sind ungültig")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	start := time.Now()
	ws, err := cfg.connect(ctx)
	if err != nil {
		return errors.New("Modal nicht erreichbar. Host, Proxy-Token, T4-Verfügbarkeit und Modellstart prüfen")
	}
	defer ws.Close()
	fmt.Printf("Verbindungsaufbau inklusive Modellstart: %v\n", time.Since(start).Round(time.Millisecond))
	p90, err := probeModal(ws)
	if err != nil {
		return err
	}
	fmt.Printf("Modelltest mit drei Stimmmerkmalen und Netzweg, p90: %v für 800 ms Audio\n", p90.Round(time.Millisecond))
	if p90 >= 800*time.Millisecond {
		return errors.New("Keine Echtzeitreserve. Modal ausgeschaltet lassen")
	}
	return nil
}

func probeModal(ws *websocket.Conn) (time.Duration, error) {
	ack, err := modalExchange(ws, []byte("TEST"), 4, 10*time.Second)
	if err != nil || string(ack) != "ZK05" {
		return 0, errSeparator
	}
	var times []time.Duration
	for range 10 {
		start := time.Now()
		if _, err := modalExchange(ws, make([]byte, hop*1920), outputSize, 4*time.Second); err != nil {
			return 0, errSeparator
		}
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	return times[8], nil
}
