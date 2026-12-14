package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/term"
	_ "modernc.org/sqlite"
)

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
 PRAGMA busy_timeout=3000;
 PRAGMA foreign_keys=ON;
 CREATE TABLE IF NOT EXISTS users(id INTEGER PRIMARY KEY,name TEXT UNIQUE NOT NULL,salt BLOB NOT NULL,hash BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS sessions(digest TEXT PRIMARY KEY,uid INTEGER NOT NULL REFERENCES users(id),expires INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS usage(uid INTEGER REFERENCES users(id),day TEXT,seconds INTEGER NOT NULL,PRIMARY KEY(uid,day));
 CREATE TABLE IF NOT EXISTS gpu_usage(month TEXT PRIMARY KEY,seconds INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS meters(uid INTEGER REFERENCES users(id) ON DELETE CASCADE,day TEXT,credited INTEGER NOT NULL DEFAULT 0,audio INTEGER NOT NULL DEFAULT 0,chars INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(uid,day));
 CREATE TABLE IF NOT EXISTS noise_profile(id INTEGER PRIMARY KEY CHECK(id=1), strength INTEGER NOT NULL CHECK(strength BETWEEN 0 AND 2));
 CREATE TABLE IF NOT EXISTS speech_profile(id INTEGER PRIMARY KEY CHECK(id=1),ms INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS performance(id INTEGER PRIMARY KEY,mode INTEGER,pause INTEGER,total INTEGER,failed INTEGER,unknown INTEGER,fast INTEGER,median INTEGER,p90 INTEGER,average INTEGER);
 CREATE TABLE IF NOT EXISTS preferences(id INTEGER PRIMARY KEY CHECK(id=1),mode TEXT NOT NULL,minutes INTEGER NOT NULL,daily INTEGER NOT NULL,paused INTEGER NOT NULL,reversed INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS credentials(provider TEXT PRIMARY KEY, encrypted BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS changes(id INTEGER PRIMARY KEY,ts INTEGER NOT NULL,actor INTEGER NOT NULL,action TEXT NOT NULL,target INTEGER NOT NULL);`)
	if err == nil {
		err = migrateUsers(db)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrateUsers(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, name := range []string{"admin", "disabled", "daily_minutes"} {
		var found bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('users') WHERE name=?)", name).Scan(&found); err != nil {
			return err
		}
		if !found {
			if _, err = tx.Exec("ALTER TABLE users ADD COLUMN " + name + " INTEGER NOT NULL DEFAULT 0"); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func makeAdmin(db *sql.DB, name string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var uid int64
	if tx.QueryRow("SELECT id FROM users WHERE name=?", name).Scan(&uid) != nil {
		return errors.New("Konto nicht gefunden")
	}
	if _, err = tx.Exec("UPDATE users SET admin=1,disabled=0 WHERE id=?", uid); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM sessions WHERE uid=?", uid); err != nil {
		return err
	}
	return tx.Commit()
}

func derive(pw, salt []byte) []byte { return argon2.IDKey(pw, salt, 3, 64*1024, 2, 32) }

type executor interface {
	Exec(string, ...any) (sql.Result, error)
}

func createUser(db executor, name string, pw []byte) error {
	if name == "" || len(name) > 80 || strings.TrimSpace(name) != name || utf8.RuneCount(pw) < 12 || len(pw) > 512 {
		return errors.New("Name 1–80 Bytes, Passwort mindestens 12 Zeichen und maximal 512 Bytes")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	_, err := db.Exec("INSERT INTO users(name,salt,hash) VALUES(?,?,?)", name, salt, derive(pw, salt))
	if err != nil {
		return errors.New("Konto konnte nicht angelegt werden. Name schon vergeben?")
	}
	return nil
}

func addUser(db *sql.DB, name string) error {
	fmt.Print("Passwort: ")
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return errors.New("Interaktives Terminal erforderlich")
	}
	defer clear(pw)
	fmt.Print("Wiederholen: ")
	again, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	defer clear(again)
	if err != nil || subtle.ConstantTimeCompare(pw, again) != 1 {
		return errors.New("Eingaben stimmen nicht überein")
	}
	if err = createUser(db, name, pw); err == nil {
		fmt.Println("Konto angelegt.")
	}
	return err
}

const cookieName = "__Host-zweiklang"
const lifetime = 12 * time.Hour

func digest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (a *app) valid(token string) int64 {
	var uid int64
	if a.db.QueryRow("SELECT uid FROM sessions JOIN users ON users.id=sessions.uid WHERE digest=? AND expires>? AND disabled=0", token, time.Now().Unix()).Scan(&uid) != nil {
		return 0
	}
	return uid
}

func (a *app) session(r *http.Request) (int64, string, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil || len(c.Value) != 64 {
		return 0, "", false
	}
	token := digest(c.Value)
	uid := a.valid(token)
	return uid, token, uid != 0
}

// Small private installation. Bound total work and concurrent Argon2 memory,
// independent of client supplied forwarding headers.
type loginGate struct {
	sync.Mutex
	reset          time.Time
	attempts       map[string]int
	total, running int
}

func (g *loginGate) begin(name string) bool {
	g.Lock()
	defer g.Unlock()
	if time.Now().After(g.reset) {
		g.reset = time.Now().Add(time.Minute)
		g.attempts = make(map[string]int)
		g.total = 0
	}
	if g.total >= 20 || g.running >= 2 || g.attempts[name] >= 5 {
		return false
	}
	g.total++
	g.running++
	g.attempts[name]++
	return true
}
func (g *loginGate) done() { g.Lock(); g.running--; g.Unlock() }

func (a *app) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		http.Error(w, "Ungültige Eingabe", 400)
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if !a.gate.begin("login:" + name) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(429)
		a.render(w, 0, "Zu viele Versuche. Bitte eine Minute warten.")
		return
	}
	defer a.gate.done()
	var uid int64
	salt, hash := make([]byte, 16), make([]byte, 32)
	var admin bool
	err := a.db.QueryRow("SELECT id,salt,hash,admin FROM users WHERE name=? AND disabled=0", name).Scan(&uid, &salt, &hash, &admin)
	if subtle.ConstantTimeCompare(derive([]byte(r.PostForm.Get("password")), salt), hash) != 1 || err != nil {
		w.WriteHeader(401)
		a.render(w, 0, "Benutzername oder Passwort stimmt nicht.")
		return
	}
	b := make([]byte, 32)
	rand.Read(b)
	raw := hex.EncodeToString(b)
	_, _ = a.db.Exec("DELETE FROM sessions WHERE expires<=?", time.Now().Unix())
	result, err := a.db.Exec("INSERT INTO sessions SELECT ?,id,? FROM users WHERE id=? AND hash=? AND disabled=0 AND admin=?", digest(raw), time.Now().Add(lifetime).Unix(), uid, hash, admin)
	if err != nil {
		http.Error(w, "Anmeldung fehlgeschlagen", 500)
		return
	}
	if n, _ := result.RowsAffected(); n != 1 {
		http.Error(w, "Konto geändert. Bitte neu anmelden.", 401)
		return
	}
	setCookie(w, raw, int(lifetime.Seconds()))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func setCookie(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: value, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (a *app) logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(cookieName); err == nil {
		token := digest(cookie.Value)
		a.mu.Lock()
		_, err := a.db.Exec("DELETE FROM sessions WHERE digest=?", token)
		for _, s := range a.active {
			if s.token == token {
				s.cancel()
			}
		}
		a.mu.Unlock()
		if err != nil {
			http.Error(w, "Abmeldung fehlgeschlagen", 500)
			return
		}
	}
	setCookie(w, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
