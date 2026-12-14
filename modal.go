package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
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
	device   *deviceLink
	filter   *guidedFilter
	config   modalSettings
	next     Transcriber
	onDevice func(string)
}

func (c modalSettings) connect(ctx context.Context) (*websocket.Conn, error) {
	d := websocket.Dialer{HandshakeTimeout: 240 * time.Second}
	headers := http.Header{}
	headers.Set("Modal-Key", c.key)
	headers.Set("Modal-Secret", c.secret)
	ws, resp, err := d.DialContext(ctx, "wss://"+c.host+"/separate?device=1", headers)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		return nil, modalFailure(code, err)
	}
	return ws, nil
}

type modalError string

func (e modalError) Error() string { return string(e) }

func modalFailure(code int, err error) modalError {
	var timeout net.Error
	switch {
	case code == 401 || code == 403:
		return "Modal verweigert den Zugriff. Proxy-Token und Umgebung prüfen."
	case code == 404:
		return "Modal-Funktion nicht gefunden. Adresse und Deployment prüfen."
	case code == 429:
		return "Modal begrenzt die Anfragen. Bitte später erneut versuchen."
	case code == 504 || (errors.As(err, &timeout) && timeout.Timeout()):
		return "Zeitüberschreitung beim GPU-Start. In Modal die Warteschlange und den Modellstart prüfen."
	case code >= 500:
		return modalError(fmt.Sprintf("Modal meldet HTTP %d. GPU-Verfügbarkeit und Container-Logs prüfen.", code))
	default:
		return "Modal-Verbindung fehlgeschlagen. Host, Netzwerk und Deployment prüfen."
	}
}

var deviceName = regexp.MustCompile(`^[a-zA-Z0-9 ._()+/-]{1,96}$`)

// Older workers return only ZK05. New workers can append the CUDA device name.
func modalHello(ws *websocket.Conn, hello []byte, report func(string)) error {
	ack, err := modalExchange(ws, hello, 4, 100, 10*time.Second)
	if err != nil || len(ack) < 4 || string(ack[:4]) != "ZK05" {
		return errSeparator
	}
	if len(ack) > 4 {
		name := string(ack[4:])
		if !deviceName.MatchString(name) {
			return errSeparator
		}
		if report != nil {
			report(name)
		}
	}
	return nil
}

func modalExchange(ws *websocket.Conn, b []byte, minimum, size int, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	ws.SetWriteDeadline(deadline)
	ws.SetReadDeadline(deadline)
	ws.SetReadLimit(int64(size))
	if ws.WriteMessage(websocket.BinaryMessage, b) != nil {
		return nil, errSeparator
	}
	kind, reply, err := ws.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || len(reply) < minimum || len(reply) > size {
		return nil, errSeparator
	}
	return reply, nil
}

func (t modalTranscriber) Run(parent context.Context, s streamSpec, audio <-chan []byte, out chan<- event) error {
	if t.device != nil {
		return t.device.run(parent, s, audio, out, t.next, t.filter, t.config.processor)
	}
	ws, err := t.config.connect(parent)
	if err != nil {
		return err
	}
	return runModal(parent, ws, t.next, s, audio, out, t.onDevice, t.filter)
}

func runModal(parent context.Context, ws *websocket.Conn, next Transcriber, s streamSpec, audio <-chan []byte, out chan<- event, report func(string), filter *guidedFilter) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer ws.Close()
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	hello := binary.LittleEndian.AppendUint32([]byte("ZK05"), uint32(s.rate))
	if modalHello(ws, hello, report) != nil {
		return errSeparator
	}
	return runBlocks(ctx, s, audio, out, next, func(block []byte) ([]byte, error) {
		reply, err := modalExchange(ws, block, outputSize, outputSize, 1500*time.Millisecond)
		if err == nil && filter != nil {
			filter.process(block, reply)
		}
		return reply, err
	})
}

// Explicit CLI only. No user audio, account database or other API calls.
func checkModal() error {
	cfg, ok := modalConfig()
	if !ok {
		return errors.New("Modal-Host und Proxy-Zugang fehlen oder sind ungültig")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	start := time.Now()
	ws, err := cfg.connect(ctx)
	if err != nil {
		return err
	}
	defer ws.Close()
	fmt.Printf("Verbindungsaufbau inklusive Modellstart: %v\n", time.Since(start).Round(time.Millisecond))
	p90, err := probeModal(ws)
	if err != nil {
		return errors.New("GPU verbunden, aber Modelltest fehlgeschlagen. Container-Logs prüfen.")
	}
	fmt.Printf("Modelltest mit drei Stimmmerkmalen und Netzweg, p90: %v für 800 ms Audio\n", p90.Round(time.Millisecond))
	if p90 >= 800*time.Millisecond {
		return errors.New("Keine Echtzeitreserve. Modal ausgeschaltet lassen")
	}
	return nil
}

func probeModal(ws *websocket.Conn) (time.Duration, error) {
	if modalHello(ws, []byte("TEST"), func(name string) { fmt.Println("GPU:", name) }) != nil {
		return 0, errSeparator
	}
	var times []time.Duration
	for range 10 {
		start := time.Now()
		if _, err := modalExchange(ws, make([]byte, hop*1920), outputSize, outputSize, 4*time.Second); err != nil {
			return 0, errSeparator
		}
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	return times[8], nil
}
