package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"
)

func parseSpec(r *http.Request) (streamSpec, bool) {
	q := r.URL.Query()
	rate, err := strconv.Atoi(q.Get("rate"))
	if err != nil || rate < 8000 || rate > 96000 || rate%50 != 0 {
		return streamSpec{}, false
	}
	for _, p := range pairs {
		if p.First == q.Get("a") && p.Second == q.Get("b") {
			return streamSpec{p, rate}, true
		}
		if p.Second == q.Get("a") && p.First == q.Get("b") {
			return streamSpec{pair{p.Second, p.First, p.Right, p.Left}, rate}, true
		}
	}
	return streamSpec{}, false
}

type control struct {
	Type, Lang string
	ID         int64
	Name, Code string
}

func readClient(ctx context.Context, conn *websocket.Conn, size int, audio chan<- []byte, commands chan<- control, clock *frameClock, link *deviceLink) {
	if link != nil {
		conn.SetReadLimit(outputSize + 4)
	} else {
		conn.SetReadLimit(int64(size))
	}
	start := time.Now()
	frames, controls := 0, 0
	for {
		conn.SetReadDeadline(time.Now().Add(8 * time.Second))
		kind, b, err := conn.ReadMessage()
		if err != nil || ctx.Err() != nil {
			return
		}
		elapsed := time.Since(start)
		switch kind {
		case websocket.BinaryMessage:
			if link != nil && len(b) == outputSize+4 {
				if !link.accept(b) {
					return
				}
				continue
			}
			frames++
			if len(b) != size || frames > 50+int(elapsed/(20*time.Millisecond)) {
				return
			}
			clock.mark(time.Now(), 0, "")
			select {
			case audio <- b:
			default:
				return
			}
		case websocket.TextMessage:
			controls++
			var cmd control
			if len(b) > 256 || controls > 12+int(elapsed/time.Second)*3 || json.Unmarshal(b, &cmd) != nil {
				return
			}
			switch cmd.Type {
			case "stop":
				return
			case "ping":
				continue
			case "choose", "host", "lock", "unlock", "allow", "remove", "mute", "unmute":
				select {
				case commands <- cmd:
				default:
					return
				}
			default:
				return
			}
		default:
			return
		}
	}
}

func (a *app) stream(w http.ResponseWriter, r *http.Request) {
	uid, token, ok := a.session(r)
	if !ok {
		http.Error(w, "Anmeldung erforderlich", 401)
		return
	}
	spec, ok := parseSpec(r)
	if !ok {
		http.Error(w, "Ungültiges Audioformat oder Sprachpaar", 400)
		return
	}
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: func(r *http.Request) bool {
		return r.Header.Get("Origin") == a.origin
	}}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	send := func(m message) bool {
		if m.Type == "" {
			return true
		}
		conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		return conn.WriteJSON(m) == nil
	}
	fail := func(msg string) { send(message{Type: "error", Text: msg}) }
	unlock, err := holdRelease()
	if err != nil {
		fail("Die App wird aktualisiert. Bitte gleich erneut starten.")
		return
	}
	defer unlock()

	a.mu.Lock()
	var individual int
	if err := a.db.QueryRow("SELECT daily_minutes FROM users WHERE id=?", uid).Scan(&individual); err != nil {
		a.mu.Unlock()
		fail("Konto nicht verfügbar. Bitte neu anmelden.")
		return
	}
	pause := a.pauseMS
	mode, stt, mt, limit := a.mode, a.stt, a.mt, a.daily
	shared := r.URL.Query().Get("shared") == "1"
	gpu := r.URL.Query().Get("gpu") == "1"
	device := r.URL.Query().Get("device")
	if device != "" && (!gpu || (device != "cpu" && device != "webgpu")) {
		a.mu.Unlock()
		fail("Geräteauswahl ungültig.")
		return
	}
	usingModal := gpu && device == ""
	var link *deviceLink
	var requests <-chan []byte
	var fallback <-chan struct{}
	var online <-chan string
	check := shared && r.URL.Query().Get("check") == "1"
	noise := r.URL.Query().Get("noise")
	if (noise != "off" && noise != "standard" && noise != "ai" && noise != "") || noise == "ai" && (!gpu || check) {
		a.mu.Unlock()
		fail("KI-Filter benötigt die freigegebene Modal-Stimmtrennung. Bitte Modus prüfen.")
		return
	}
	duration := a.duration
	var current *activeStream
	channels := 1
	if mode == "demo" {
		channels = 0
	}
	if gpu {
		cfg, ok := modalConfig()
		if check || !ok || !modalEnabled() || mode != "live" || !a.isAdmin(uid) {
			a.mu.Unlock()
			fail("Modal-Test nicht freigegeben. Bitte neu laden.")
			return
		}
		var filter *guidedFilter
		if noise == "ai" {
			filter = &guidedFilter{strength: a.noiseStrength}
		}
		if !usingModal {
			link = newDeviceLink()
			requests, fallback, online = link.requests, link.switchToModal, link.online
		}
		stt = modalTranscriber{device: link, filter: filter, config: cfg, next: deepgram{pauseMS: pause, key: a.keys.deep, multichannel: true}, onDevice: func(name string) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.active[uid] == current {
				a.gpuName = name
			}
		}}
		channels = 4
	} else if check {
		stt = micCheck{}
		channels = 0
		duration = min(duration, 3*time.Minute)
	} else if mode == "table" {
		if shared {
			stt = deepgram{pauseMS: pause, key: a.keys.deep}
		} else {
			channels = 4
		}
	}
	if channels > 0 {
		mt = usageTranslator{mt, a.db, uid}
	}
	if a.paused || (r.URL.Query().Get("mode") != mode && !(mode == "demo" && !r.URL.Query().Has("mode"))) {
		a.mu.Unlock()
		fail("Betriebsmodus geändert oder Start gesperrt. Bitte Seite neu laden.")
		return
	}
	if individual > 0 {
		limit = individual * 60
	}
	ctx, cancel := context.WithTimeout(r.Context(), duration)
	defer cancel()
	current = &activeStream{token: token, cancel: cancel}
	previous := a.active[uid]
	if a.valid(token) != uid || previous != nil && previous.token != token {
		a.mu.Unlock()
		fail("Sitzung abgelaufen oder Konto bereits in Benutzung.")
		return
	}
	if usingModal && a.gpuBusy {
		a.mu.Unlock()
		fail("Die GPU verarbeitet bereits ein Gespräch. Bitte später erneut versuchen.")
		return
	}
	if usingModal {
		a.gpuBusy = true

	}
	if previous != nil {
		previous.cancel()
	}
	a.active[uid] = current
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if usingModal {
			a.gpuBusy = false
			a.gpuName = ""
		}
		if a.active[uid] == current {
			delete(a.active, uid)
		}
		a.mu.Unlock()
	}()

	deadline, _ := ctx.Deadline()
	reserve := func() (int, bool) {
		left, ok := a.reserveStream(uid, limit, channels, usingModal, usageDay())
		if !ok {
			if left < 0 {
				fail("Monatslimit für Modal GPU erreicht. Ohne Stimmtrennung neu starten.")
			} else {
				fail("Tageslimit erreicht oder Zähler nicht verfügbar.")
			}
		}
		return left, ok
	}
	remaining, ok := reserve()
	available := func() int { return min(remaining, int(time.Until(deadline)/time.Second)+1) }
	if !ok {
		return
	}
	// End all pipelines on a read failure, even while a provider is connecting.
	audio := make(chan []byte, 50)
	commands := make(chan control, 8)
	input := audio
	var room *sharedRoom
	var updates <-chan struct{}
	var rotate <-chan time.Time
	writeRoom := func(v any) bool {
		conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		return conn.WriteJSON(v) == nil
	}
	if shared {
		input = make(chan []byte, 50)
		host := &seat{id: 1, name: "Gastgeber", approved: true, microphone: microphone{frames: input}}
		room = &sharedRoom{ctx: ctx, cancel: cancel, app: a, mode: mode, gpu: gpu, noise: noise, check: check, seats: []*seat{host}, next: 1, updates: make(chan struct{}, 1)}
		defer room.close()
		updates = room.updates
		if r.URL.Query().Get("listen") == "1" {
			host.frames = nil
			input = nil
		}
	}
	var clock, inputClock *frameClock
	var stats measurement
	if channels > 0 {
		clock = &frameClock{}
		if !shared {
			inputClock = clock
		}
		stats.Pause = endpointMS(pause, channels == 4)
		if shared {
			stats.Mode = 1
		}
		if link != nil {
			stats.Mode += 5
		} else if gpu {
			stats.Mode += 3
		} else if channels == 4 {
			stats.Mode = 2
		}
		defer func() {
			cancel()
			if err := stats.save(a.db); err != nil {
				log.Print("Gesprächsstatistik konnte nicht gespeichert werden")
			}
		}()
	}
	size := 2 * spec.rate / 50
	go func() { defer cancel(); readClient(ctx, conn, size, input, commands, inputClock, link) }()
	if shared {
		spec.rate = 16000
	}
	events := make(chan event, 16)
	ended := make(chan error, 1)
	warmingUp := usingModal
	if warmingUp && !send(message{Type: "alive", Seconds: available()}) {
		return
	}
	go func() { ended <- stt.Run(ctx, spec, audio, events) }()
	c := newConversation(spec.pair)
	c.shared = shared
	done := make(chan result, 4)
	go c.worker(ctx, mt, done)
	if mode == "table" || mode == "live" {
		// Rapid turns can finish together. Results update their own card.
		go c.worker(ctx, mt, done)
		go c.worker(ctx, mt, done)
	}
	heartbeat := time.NewTicker(2 * time.Second)
	defer heartbeat.Stop()
	quota := time.NewTicker(5 * time.Second)
	defer quota.Stop()
	for {
		var m message
		if ctx.Err() != nil {
			if ctx.Err() == context.DeadlineExceeded {
				fail("Zeitlimit erreicht. Bitte neu starten.")
			}
			return
		}
		select {
		case <-ctx.Done():
			continue
		case b := <-requests:
			conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if conn.WriteMessage(websocket.BinaryMessage, b) != nil {
				return
			}
			continue
		case <-fallback:
			requests, fallback = nil, nil
			a.mu.Lock()
			if a.gpuBusy || a.active[uid] != current || !a.isAdmin(uid) || a.valid(token) != uid || !modalEnabled() || ctx.Err() != nil {
				a.mu.Unlock()
				fail("Gerät zu langsam und Modal nicht verfügbar. Bitte neu starten.")
				return
			}
			a.gpuBusy, usingModal = true, true
			a.mu.Unlock()
			if !a.reserveFallback(usageDay()) {
				fail("Gerät zu langsam und Modal-Minuten nicht verfügbar.")
				return
			}
			stats.Mode += 2
			m = message{Type: "switching", Text: "Gerät zu langsam. Modal startet. Bitte warten, bis wieder Live erscheint. Währenddessen fehlt die Übersetzung."}
			if room != nil {
				room.mu.Lock()
				room.broadcast(m)
				room.mu.Unlock()
			}
			if !send(m) {
				return
			}
			close(link.grant)
			continue
		case name := <-online:
			a.mu.Lock()
			a.gpuName = name
			a.mu.Unlock()
			m = message{Type: "switched", GPUName: name}
			if room != nil {
				room.mu.Lock()
				room.broadcast(m)
				room.mu.Unlock()
			}
		case <-updates:
			if !writeRoom(room.state()) {
				return
			}
		case <-rotate:
			room.mu.Lock()
			invite := room.rotate()
			room.mu.Unlock()
			if !writeRoom(invite) {
				return
			}
		case <-heartbeat.C:
			if a.valid(token) != uid {
				fail("Sitzung beendet. Bitte neu anmelden.")
				return
			}
			m.Type = "alive"
		case <-quota.C:
			remaining, ok = reserve()
			if !ok {
				return
			}
			m = message{Type: "alive", Seconds: available()}
			if room != nil {
				room.clock(m.Seconds)
			}
		case reason := <-ended:
			if msg, ok := reason.(modalError); ok {
				fail(msg.Error())
				return
			}
			if reason == errSeparator {
				fail("Stimmtrennung nicht verfügbar oder zu langsam. Gespräch beendet.")
				return
			}
			fail("Spracherkennung unterbrochen. Bitte neu starten.")
			return
		case e := <-events:
			if e.Ready {
				warmingUp = false
				m = message{Type: "ready", Seconds: available()}
				if link != nil {
					m.GPUName = map[string]string{"cpu": "Gerät · CPU", "webgpu": "Gerät · WebGPU"}[device]
				} else if gpu {
					a.mu.Lock()
					m.GPUName = a.gpuName
					a.mu.Unlock()
				}
				if room != nil && rotate == nil {
					ticker := time.NewTicker(time.Minute)
					defer ticker.Stop()
					rotate = ticker.C
					a.mu.Lock()
					current.room = room
					a.mu.Unlock()
					room.mu.Lock()
					room.seconds = m.Seconds
					invite := room.rotate()
					room.mu.Unlock()
					if !writeRoom(invite) || !writeRoom(room.state()) {
						return
					}
					go room.mix(audio, clock)
				}
			} else {
				m, err = c.accept(e)
				if clock != nil && m.Type == "segment" {
					seg := c.segments[m.ID]
					seg.origin, seg.mic = clock.lookup(e)
					m.Microphone = seg.mic
					stats.Total++
				}
			}
		case cmd := <-commands:
			if cmd.Type == "choose" && spec.other(cmd.Lang) != "" {
				m, err = c.choose(cmd.ID, cmd.Lang)
			} else if room != nil && rotate != nil {
				if inv := room.manage(cmd); inv != nil && !writeRoom(*inv) {
					return
				}
				if cmd.Type == "allow" && !room.admitted(cmd.ID) {
					m = message{Type: "denied", ID: cmd.ID}
				}
			}
		case res := <-done:
			m = c.complete(res)
		}
		if err != nil {
			fail("Ein Textabschnitt war zu groß. Bitte neu starten.")
			return
		}
		if clock != nil && m.Type == "segment" {
			stats.observe(c.segments[m.ID], m, time.Now())
			// Stop closes the browser socket immediately. Send the latest
			// counters with each stable update instead of waiting for Stop.
			if mode != "demo" && !check {
				report := stats.summary()
				m.Report = &report
			}
		}
		if warmingUp && m.Type == "alive" {
			a.mu.Lock()
			m.GPUName = a.gpuName
			a.mu.Unlock()
		}
		if !send(m) {
			return
		}
		if room != nil && (m.Type == "dismiss" || m.Type == "partial" || m.Type == "segment") {
			m.Report = nil
			room.publish(m)
		}
	}
}
