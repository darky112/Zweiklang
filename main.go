package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"
)

//go:embed web
var assets embed.FS
var page = template.Must(template.ParseFS(assets, "web/index.html"))

const (
	listenAddr  = "127.0.0.1:8080"
	localOrigin = "http://localhost:8080"
)

type config struct {
	origin, mode string
	duration     time.Duration
	daily        int
}

func configuration() (config, error) {
	c := config{env("ORIGIN", localOrigin), env("MODE", "demo"), 0, 0}
	u, err := url.Parse(c.origin)
	if err != nil || u.Hostname() == "" || c.origin != "https://"+u.Host && !(c.mode == "demo" && c.origin == localOrigin) {
		return c, errors.New("ORIGIN muss eine HTTPS-Origin ohne Pfad sein (lokale Demo ausgenommen)")
	}
	if c.mode != "demo" && c.mode != "live" && c.mode != "table" {
		return c, errors.New("MODE muss demo, live oder table sein")
	}
	m, _ := strconv.Atoi(env("STREAM_MINUTES", "120"))
	d, _ := strconv.Atoi(env("DAILY_MINUTES", "120"))
	if m < 1 || m > 120 || d < 1 || d > 1440 {
		return c, errors.New("Minutenlimits ungültig")
	}
	c.duration = time.Duration(m) * time.Minute
	c.daily = d * 60
	return c, nil
}

func env(key, fallback string) string {
	if s := os.Getenv(key); s != "" {
		return s
	}
	return fallback
}

type activeStream struct {
	token  string
	cancel context.CancelFunc
	room   *sharedRoom
}
type app struct {
	config
	paused, reversed bool
	pauseMS          int
	noiseStrength    int
	keys             providerKeys
	keyPath          string
	db               *sql.DB
	stt              Transcriber
	mt               Translator
	gate             loginGate
	mu               sync.Mutex
	gpuName          string // protected by mu
	gpuBusy          bool   // protected by mu
	active           map[int64]*activeStream
	invites          sync.Map
	joining          chan struct{}
}

func newApp(c config, db *sql.DB) *app {
	return &app{config: c, db: db, stt: demo{}, mt: demo{}, active: make(map[int64]*activeStream), joining: make(chan struct{}, 64), keyPath: vaultPath(),
		keys: providerKeys{deepSource: serverSource, googleSource: serverSource}}
}

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "setup-modal" {
		return setupModal(os.Args[2:])
	}
	if len(os.Args) == 2 && os.Args[1] == "check-modal" {
		return checkModal()
	}
	db, err := openDB(env("DB_PATH", "translater.db"))
	if err != nil {
		return errors.New("SQLite konnte nicht geöffnet werden")
	}
	defer db.Close()
	if len(os.Args) > 1 {
		if len(os.Args) == 3 && os.Args[1] == "add-user" {
			return addUser(db, os.Args[2])
		}
		if len(os.Args) == 3 && os.Args[1] == "make-admin" {
			if makeAdmin(db, os.Args[2]) != nil {
				return errors.New("Admin konnte nicht eingerichtet werden. Bitte Kontonamen prüfen.")
			}
			log.Print("Adminrechte eingerichtet. Bitte neu anmelden.")
			return nil
		}
		return errors.New("Aufruf: translater [add-user BENUTZER | make-admin BENUTZER]")
	}
	c, err := configuration()
	if err != nil {
		return err
	}
	a := newApp(c, db)
	if err := a.loadSettings(); err != nil {
		return err
	}
	s := http.Server{Addr: listenAddr, Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384, ErrorLog: log.New(io.Discard, "", 0)}
	log.Printf("Zweiklang (%s) im Browser öffnen: %s/", a.mode, c.origin)
	if s.ListenAndServe() != nil {
		return errors.New("HTTP-Server beendet oder Port belegt")
	}
	return nil
}

func (a *app) sameOrigin(r *http.Request) bool {
	values := r.Header.Values("Origin")
	return len(values) == 1 && values[0] == a.origin
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		var ok bool
		if err := a.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users LIMIT 1)").Scan(&ok); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		uid, _, _ := a.session(r)
		a.render(w, uid, "")
	})
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("GET /stream", a.stream)
	mux.HandleFunc("GET /join", func(w http.ResponseWriter, r *http.Request) { a.render(w, -1, "") })
	mux.HandleFunc("GET /guest", a.guest)
	mux.HandleFunc("GET /admin", a.adminPage)
	mux.HandleFunc("POST /admin", a.adminPost)
	static := http.FileServerFS(assets)
	for _, file := range []string{"style.css", "app.js", "device.js", "separator.js", "guest.js", "desk.js", "noise.js", "cost.js", "pcm.js", "admin.css"} {
		mux.Handle("GET /web/"+file, static)
	}
	u, _ := url.Parse(a.origin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "microphone=(self), camera=()")
		scheme := "wss://"
		if u.Scheme == "http" {
			scheme = "ws://"
		}
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; connect-src 'self' "+scheme+u.Host+"; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		// Keep cookies, forms and WebSockets on one origin even when the
		// demo is opened via the numeric loopback address.
		if a.origin == localOrigin && r.Host == listenAddr &&
			r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			http.Redirect(w, r, localOrigin+"/", http.StatusFound)
			return
		}
		if r.Host != u.Host || (r.Method == "POST" || r.URL.Path == "/stream" || r.URL.Path == "/guest") && !a.sameOrigin(r) {
			http.Error(w, "Zugriff verweigert", 403)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (a *app) render(w http.ResponseWriter, uid int64, msg string) {
	a.mu.Lock()
	mode, paused, reversed, minutes := a.mode, a.paused, a.reversed, int(a.duration/time.Minute)
	a.mu.Unlock()
	admin := uid > 0 && a.isAdmin(uid)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, struct {
		Signed, Demo, Table, Admin, Paused, Reversed bool
		Message                                      string
		Pairs                                        []pair
		Minutes                                      int
		Guest, GPU                                   bool
		Version                                      string
	}{uid > 0, mode == "demo", mode == "table", admin, paused, reversed, msg, pairs, minutes, uid < 0, admin && mode == "live" && modalEnabled(), buildVersion})
}
