package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	qrcode "github.com/skip2/go-qrcode"
)

const (
	maxSeats       = 8               // approved seats, including the host
	maxWaiting     = 8               // guests waiting for approval
	approvalWindow = 2 * time.Minute // how long the host has to approve a guest
)

// Reasons a guest connection ends, shown on the guest's phone.
var farewells = map[string]string{
	"ended":   "Der Gastgeber hat das Gespräch beendet.",
	"removed": "Der Gastgeber hat dich vom Tisch entfernt.",
	"locked":  "Der Tisch wurde gesperrt.",
	"slow":    "Verbindung zu langsam. Bitte erneut beitreten.",
}

type seat struct {
	microphone
	id       int
	name     string
	approved bool
	expires  time.Time
	send     chan any
	cancel   context.CancelFunc
	reason   string // set under the room lock before cancel
	code     string
	from     int64
	muted    bool
	quality  int
}
type participant struct {
	ID             int
	Name           string
	Mic, Approved  bool
	Muted          bool
	Quality, Level int
}
type roster struct {
	Type   string
	People []participant
	Active int
	Locked bool
}
type invitation struct{ Type, Link, Image string }
type sharedRoom struct {
	mu              sync.Mutex
	ctx             context.Context
	cancel          context.CancelFunc
	app             *app
	seats           []*seat
	next, active    int
	token           string
	until           time.Time
	locked, changed bool
	updates         chan struct{}
	mode            string
	check           bool
	gpu             bool
	noise           string
	elapsed, lastID int64
	seconds         int
}

func validName(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 24 && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func (r *sharedRoom) rotate() invitation {
	if r.token != "" {
		r.app.invites.Delete(r.token)
		r.token = ""
	}
	inv := invitation{Type: "invite"}
	if !r.locked && r.ctx.Err() == nil {
		r.token = rand.Text()
		if r.noise == "ai" {
			r.token = "ai-" + r.token
		} else if r.noise == "off" {
			r.token = "off-" + r.token
		}
		if r.gpu {
			r.token = "gpu-" + r.token
		}
		if r.check {
			r.token = "test-" + r.token
		}
		r.until = time.Now().Add(time.Minute)
		r.app.invites.Store(r.token, r)
		inv.Link = r.app.origin + "/join#" + r.token
		png, _ := qrcode.Encode(inv.Link, qrcode.Medium, 300)
		inv.Image = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	return inv
}
func (r *sharedRoom) close() {
	r.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.app.invites.Delete(r.token)
}
func (r *sharedRoom) remove(p *seat) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, other := range r.seats {
		if other == p {
			r.seats = append(r.seats[:i], r.seats[i+1:]...)
			r.changed = true
			break
		}
	}
}

// counts returns approved seats (including the host) and waiting guests.
// The caller holds r.mu.
func (r *sharedRoom) counts() (approved, waiting int) {
	now := time.Now()
	for _, p := range r.seats {
		if p.approved {
			approved++
		} else if now.Before(p.expires) {
			waiting++
		}
	}
	return
}

// end disconnects a guest with a reason. The caller holds r.mu.
func (p *seat) end(reason string) {
	if p.reason == "" {
		p.reason = reason
	}
	p.cancel()
}

// offer queues a message; a guest that cannot keep up is dropped.
// The caller holds r.mu.
func (p *seat) offer(m any) {
	select {
	case p.send <- m:
	default:
		p.end("slow")
	}
}
func (r *sharedRoom) broadcast(m any) {
	for _, p := range r.seats[1:] {
		if p.approved {
			p.offer(m)
		}
	}
}
func (r *sharedRoom) publish(m message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// A correction and its translation keep the original ID. Reject updates
	// to anything that started before this guest's approval, even if delayed.
	r.lastID = max(r.lastID, m.ID+1)
	for _, p := range r.seats[1:] {
		if p.approved && m.ID >= p.from {
			p.offer(m)
		}
	}
}

func (r *sharedRoom) clock(seconds int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seconds = seconds
	r.broadcast(message{Type: "clock", Seconds: seconds})
}
func (p *seat) info() participant {
	info := participant{ID: p.id, Name: p.name, Mic: p.frames != nil, Approved: p.approved, Muted: p.muted, Quality: p.quality, Level: min(100, int(p.level))}
	return info
}
func (r *sharedRoom) state() roster {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changed = false
	people := []participant{}
	for _, p := range r.seats {
		if p.approved {
			people = append(people, p.info())
		}
	}
	// Guests only see approved people; give them their own copy of the slice.
	r.broadcast(roster{Type: "roster", People: append([]participant(nil), people...), Active: r.active, Locked: r.locked})
	now := time.Now()
	for _, p := range r.seats {
		if !p.approved && now.Before(p.expires) {
			people = append(people, p.info())
		}
	}
	return roster{Type: "roster", People: people, Active: r.active, Locked: r.locked}
}
func (r *sharedRoom) manage(c control) *invitation {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch c.Type {
	case "mute", "unmute":
		r.setMute(r.seats[0], c.Type == "mute")
	case "host":
		if validName(c.Name) {
			r.seats[0].name = c.Name
			r.changed = true
		}
	case "lock", "unlock":
		lock := c.Type == "lock"
		if lock == r.locked {
			return nil
		}
		r.locked = lock
		r.changed = true
		if lock {
			for _, p := range r.seats[1:] {
				if !p.approved {
					p.expires = time.Time{}
					p.end("locked")
				}
			}
		}
		invite := r.rotate()
		return &invite
	case "allow", "remove":
		for _, p := range r.seats[1:] {
			if int64(p.id) != c.ID {
				continue
			}
			if c.Type == "remove" {
				p.approved = false
				p.expires = time.Time{}
				p.end("removed")
			} else if approved, _ := r.counts(); !r.locked && !p.approved && time.Now().Before(p.expires) && approved < maxSeats && p.code != "" && c.Code == p.code {
				p.approved = true
				p.code = ""
				p.from = max(r.elapsed, r.lastID)
				if r.gpu {
					// Track IDs refer to the separator output, delayed by its lookahead.
					p.from = max((r.elapsed+lookaheadUS)*8, r.lastID)
				} else if r.mode == "demo" {
					p.from = max(r.elapsed*8, r.lastID)
				}
				p.offer(message{Type: "ready", Seconds: r.seconds})
			}
			r.changed = true
		}
	}
	return nil
}

func (r *sharedRoom) setMute(p *seat, mute bool) {
	if p.frames == nil || p.muted == mute {
		return
	}
	p.muted = mute
	p.level = 0
	p.envelope = [32]float64{}
	p.good, p.quality = 0, 0
	p.primed = false
	p.current = nil
	for len(p.frames) > 0 {
		<-p.frames
	}
	r.changed = true
}

func (a *app) guest(w http.ResponseWriter, req *http.Request) {
	spec, ok := parseSpec(req)
	if !ok || req.Header.Get("Origin") != a.origin {
		http.Error(w, "Zugriff verweigert", 403)
		return
	}
	// Bound connections that have not yet presented a valid invitation.
	// The slot is released as soon as the invitation has been checked.
	select {
	case a.joining <- struct{}{}:
	default:
		http.Error(w, "Bitte später versuchen", 429)
		return
	}
	var once sync.Once
	release := func() { once.Do(func() { <-a.joining }) }
	defer release()
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == a.origin }}
	ws, err := up.Upgrade(w, req, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	write := func(v any) bool {
		ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
		return ws.WriteJSON(v) == nil
	}
	reject := func() {
		write(message{Type: "error", Text: "Einladung abgelaufen, gesperrt oder Tisch voll. Bitte neuen QR-Code scannen."})
	}
	ws.SetReadLimit(512)
	ws.SetReadDeadline(time.Now().Add(6 * time.Second))
	var hello struct {
		Token, Name string
		Mic         bool
	}
	if ws.ReadJSON(&hello) != nil || !validName(hello.Name) {
		reject()
		return
	}
	raw, ok := a.invites.Load(hello.Token)
	if !ok {
		reject()
		return
	}
	r := raw.(*sharedRoom)
	r.mu.Lock()
	approved, waiting := r.counts()
	if r.token != hello.Token || r.locked || approved >= maxSeats || waiting >= maxWaiting || !time.Now().Before(r.until) || r.ctx.Err() != nil || req.URL.Query().Get("mode") != r.mode {
		r.mu.Unlock()
		reject()
		return
	}
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	r.next++
	p := &seat{id: r.next, name: hello.Name, expires: time.Now().Add(approvalWindow), send: make(chan any, 32), cancel: cancel}
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		r.mu.Unlock()
		return
	}
	p.code = fmt.Sprintf("%04d", n.Int64())
	if hello.Mic {
		p.frames = make(chan []byte, 20)
	}
	r.seats = append(r.seats, p)
	r.changed = true
	r.mu.Unlock()
	release()
	defer r.remove(p)
	if !write(message{Type: "waiting", ID: int64(p.id), Text: p.code}) {
		return
	}
	go func() {
		defer cancel()
		start := time.Now()
		frames, controls := 0, 0
		for {
			ws.SetReadLimit(int64(2 * spec.rate / 50))
			ws.SetReadDeadline(time.Now().Add(8 * time.Second))
			kind, b, err := ws.ReadMessage()
			if err != nil || ctx.Err() != nil {
				return
			}
			if kind == websocket.TextMessage {
				var cmd control
				controls++
				if controls > 12+int(time.Since(start)/time.Second)*3 || json.Unmarshal(b, &cmd) != nil {
					return
				}
				if cmd.Type == "mute" || cmd.Type == "unmute" {
					r.mu.Lock()
					if p.approved {
						r.setMute(p, cmd.Type == "mute")
					}
					r.mu.Unlock()
				} else if cmd.Type != "ping" {
					return
				}
				continue
			}
			r.mu.Lock()
			allowed := p.approved && !p.muted && p.frames != nil
			r.mu.Unlock()
			frames++
			if !allowed || len(b) != 2*spec.rate/50 || frames > 50+int(time.Since(start)/(20*time.Millisecond)) {
				return
			}
			select {
			case p.frames <- b:
			default:
				return
			}
		}
	}()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			r.mu.Lock()
			reason := p.reason
			r.mu.Unlock()
			if reason == "" && r.ctx.Err() != nil {
				reason = "ended"
			}
			if text, ok := farewells[reason]; ok {
				write(message{Type: "ended", Text: text})
			}
			return
		case <-tick.C:
			r.mu.Lock()
			expired := !p.approved && p.reason == "" && !time.Now().Before(p.expires)
			r.mu.Unlock()
			if expired {
				reject()
				return
			}
			if !write(message{Type: "alive"}) {
				return
			}
		case m := <-p.send:
			if ctx.Err() == nil && !write(m) {
				return
			}
		}
	}
}

func (r *sharedRoom) admitted(id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.seats {
		if int64(p.id) == id {
			return p.approved
		}
	}
	return false
}

// A microphone check uses the real selector and discards all audio locally.
type micCheck struct{}

func (micCheck) Run(ctx context.Context, _ streamSpec, audio <-chan []byte, out chan<- event) error {
	select {
	case out <- event{Ready: true}:
	case <-ctx.Done():
		return ctx.Err()
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-audio:
		}
	}
}
