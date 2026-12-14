package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

var invalidInput = errors.New("Bitte Eingaben prüfen und erneut versuchen.")
var wrongTarget = errors.New("Konto nicht gefunden oder Aktion für das eigene Konto gesperrt.")

// Parse and bound uploads in memory. Server-provided filenames and token URLs
// are never taken from the form or the uploaded JSON.
func readSecret(r *http.Request, provider string) (secret, error) {
	if provider == "deepgram" {
		return secret{Key: strings.TrimSpace(r.PostForm.Get("key"))}, nil
	}
	if provider != "google" || r.MultipartForm == nil {
		return secret{}, invalidInput
	}
	file, _, err := r.FormFile("json")
	if err != nil {
		return secret{}, errors.New("Bitte die JSON-Datei des Dienstkontos auswählen.")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 65537))
	if err != nil || len(data) > 65536 {
		return secret{}, errors.New("JSON-Datei unlesbar oder größer als 64 KiB.")
	}
	return secret{Project: strings.TrimSpace(r.PostForm.Get("project")), JSON: data}, nil
}

func (a *app) modify(actor int64, token string, r *http.Request) (string, error) {
	f := r.PostForm
	action := f.Get("action")
	target, _ := strconv.ParseInt(f.Get("id"), 10, 64)
	provider := f.Get("provider")
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.valid(token) != actor || !a.isAdmin(actor) {
		return "", wrongTarget
	}

	// Validate the entire candidate before committing any change. Never mix
	// credentials or a new processing mode into an existing conversation.
	opts, keys := a.options(), a.keys
	stt, mt := a.stt, a.mt
	var blob []byte
	var err error
	if action == "settings" {
		opts = options{f.Get("mode"), number(f.Get("minutes")), number(f.Get("daily")), f.Get("paused") == "on", f.Get("order") == "ru-de", opts.PauseMS, opts.NoiseStrength}
		if f.Has("noise_strength") {
			opts.NoiseStrength = number(f.Get("noise_strength"))
		}
		if f.Has("pause_ms") {
			opts.PauseMS = number(f.Get("pause_ms"))
		}
		if !opts.valid() {
			return "", invalidInput
		}
	}
	if action == "secret" {
		if provider != "deepgram" && provider != "google" {
			return "", invalidInput
		}
		switch f.Get("operation") {
		case "replace":
			s, err := readSecret(r, provider)
			if err != nil {
				return "", err
			}
			if err = keys.set(provider, s); err != nil {
				return "", err
			}
			blob, err = a.seal(provider, s)
			if err != nil {
				return "", err
			}
		case "disable":
			keys.disable(provider)
			blob = []byte{}
		case "environment":
			keys.environment(provider)
		default:
			return "", invalidInput
		}
	}
	if action == "settings" || action == "secret" {
		if len(a.active) > 0 && !opts.Paused {
			return "", errors.New("Es laufen noch Gespräche. Bitte zuerst die Aufnahmen beenden oder den Wartungsmodus aktivieren.")
		}
		stt, mt, err = keys.adapters(opts.Mode, a.origin, opts.PauseMS)
		if err != nil {
			return "", err
		}
	}
	tx, err := a.db.Begin()
	if err != nil {
		return "", storageError
	}
	defer tx.Rollback()
	msg := "saved"
	var label string
	var revoke, stop bool
	var sessionKey string
	switch action {
	case "settings":
		target = 0
		label = "Betrieb geändert"
		_, err = tx.Exec("INSERT OR REPLACE INTO preferences VALUES(1,?,?,?,?,?)", opts.Mode, opts.Minutes, opts.Daily, opts.Paused, opts.Reversed)
		if err == nil {
			_, err = tx.Exec("INSERT OR REPLACE INTO speech_profile(id,ms) VALUES(1,?)", opts.PauseMS)
		}
		if err == nil {
			_, err = tx.Exec("INSERT OR REPLACE INTO noise_profile(id,strength) VALUES(1,?)", opts.NoiseStrength)
		}
	case "secret":
		target = 0
		label = map[string]string{"google": "Google-Zugang geändert", "deepgram": "Deepgram-Zugang geändert"}[provider]
		if f.Get("operation") == "environment" {
			_, err = tx.Exec("DELETE FROM credentials WHERE provider=?", provider)
		} else {
			_, err = tx.Exec("INSERT OR REPLACE INTO credentials VALUES(?,?)", provider, blob)
		}
	case "create":
		name := strings.TrimSpace(f.Get("name"))
		if err = createUser(tx, name, []byte(f.Get("password"))); err != nil {
			return "", err
		}
		err = tx.QueryRow("SELECT id FROM users WHERE name=?", name).Scan(&target)
		label = "Konto angelegt"
		msg = "created"
	case "session":
		target, sessionKey, err = sessionByID(tx, f.Get("session"))
		if err != nil {
			return "", errors.New("Sitzung ist bereits beendet.")
		}
		_, err = tx.Exec("DELETE FROM sessions WHERE digest=?", sessionKey)
		label = "Sitzung beendet"
		msg = "revoked"
	case "stop-all":
		target = 0
		msg = "stopped"
		label = "Alle Aufnahmen beendet"
	default:
		var name string
		if tx.QueryRow("SELECT name FROM users WHERE id=?", target).Scan(&name) != nil {
			return "", wrongTarget
		}
		if actor == target && (action == "role" || action == "lock" || action == "delete") {
			return "", wrongTarget
		}
		switch action {
		case "reset":
			if a.active[target] != nil {
				return "", errors.New("Bitte zuerst die laufende Aufnahme stoppen.")
			}
			label = "Tagesverbrauch zurückgesetzt"
			_, err = tx.Exec(`INSERT INTO meters(uid,day,credited) VALUES(?1,?2,coalesce((SELECT seconds FROM usage WHERE uid=?1 AND day=?2),0))
 ON CONFLICT(uid,day) DO UPDATE SET credited=excluded.credited`, target, usageDay())
		case "edit":
			newName := strings.TrimSpace(f.Get("name"))
			limit := number(f.Get("limit"))
			if newName == "" || len(newName) > 80 || limit < 0 || limit > 1440 {
				return "", invalidInput
			}
			_, err = tx.Exec("UPDATE users SET name=?,daily_minutes=? WHERE id=?", newName, limit, target)
			if err != nil {
				return "", errors.New("Konto konnte nicht geändert werden. Name schon vergeben?")
			}
			label = "Kontodaten geändert"
			stop = true
		case "password":
			pw := []byte(f.Get("password"))
			if utf8.RuneCount(pw) < 12 || len(pw) > 512 {
				return "", errors.New("Passwort mit mindestens 12 Zeichen und maximal 512 Bytes wählen.")
			}
			salt := make([]byte, 16)
			rand.Read(salt)
			_, err = tx.Exec("UPDATE users SET hash=?,salt=? WHERE id=?", derive(pw, salt), salt, target)
			revoke = true
			label = "Passwort geändert"
		case "role":
			if f.Get("admin") != "0" && f.Get("admin") != "1" {
				return "", invalidInput
			}
			_, err = tx.Exec("UPDATE users SET admin=? WHERE id=?", f.Get("admin") == "1", target)
			revoke = true
			label = "Rolle geändert"
		case "lock":
			if f.Get("disabled") != "0" && f.Get("disabled") != "1" {
				return "", invalidInput
			}
			_, err = tx.Exec("UPDATE users SET disabled=? WHERE id=?", f.Get("disabled") == "1", target)
			revoke = true
			label = "Kontozugriff geändert"
		case "revoke":
			msg = "revoked"
			revoke = true
			label = "Alle Sitzungen beendet"
		case "stop":
			msg = "stopped"
			stop = true
			label = "Aufnahme gestoppt"
		case "delete":
			if f.Get("name") != name {
				return "", errors.New("Zur Bestätigung den exakten Kontonamen eingeben.")
			}
			for _, q := range []string{"DELETE FROM sessions WHERE uid=?", "DELETE FROM usage WHERE uid=?", "DELETE FROM changes WHERE actor=?1 OR target=?1", "DELETE FROM users WHERE id=?"} {
				if _, err = tx.Exec(q, target); err != nil {
					return "", storageError
				}
			}
			label = "Konto gelöscht"
			msg = "deleted"
			stop = true
		default:
			return "", invalidInput
		}
	}
	if err != nil {
		return "", storageError
	}
	if revoke {
		if _, err = tx.Exec("DELETE FROM sessions WHERE uid=?", target); err != nil {
			return "", storageError
		}
	}
	logTarget := target
	if action == "delete" {
		logTarget = 0
	}
	if _, err = tx.Exec("INSERT INTO changes(ts,actor,action,target) VALUES(?,?,?,?)", time.Now().Unix(), actor, label, logTarget); err != nil {
		return "", storageError
	}
	if _, err = tx.Exec("DELETE FROM changes WHERE id<=(SELECT max(id)-200 FROM changes)"); err != nil {
		return "", storageError
	}
	if tx.Commit() != nil {
		return "", storageError
	}
	if action == "secret" || action == "settings" {
		a.applyOptions(opts, keys, stt, mt)
	}
	for id, s := range a.active {
		if action == "stop-all" || opts.Paused || (id == target && (stop || revoke || s.token == sessionKey)) {
			s.cancel()
		}
	}
	return msg, nil
}

func sessionByID(tx *sql.Tx, id string) (int64, string, error) {
	rows, err := tx.Query("SELECT uid,digest FROM sessions WHERE expires>?", time.Now().Unix())
	if err != nil {
		return 0, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var uid int64
		var key string
		if err := rows.Scan(&uid, &key); err != nil {
			return 0, "", err
		}
		if digest("revoke/"+key) == id {
			return uid, key, nil
		}
	}
	return 0, "", sql.ErrNoRows
}

func (a *app) checkProvider(parent context.Context, action string) error {
	a.mu.Lock()
	keys, table, pause := a.keys, a.mode == "table", a.pauseMS
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	if action == "test-google" {
		g, err := googleFromJSON(keys.google, keys.project)
		if err == nil {
			if result, err := g.Translate(ctx, "de", "ru", "Guten Tag"); err == nil && result != "" {
				return nil
			}
		}
		return errors.New("Google-Test fehlgeschlagen. Dienstkonto, Projekt, Rechte und Abrechnung prüfen.")
	}
	if !validDeepKey(keys.deep) {
		return invalidInput
	}
	d := deepgram{key: keys.deep, multichannel: table, pauseMS: pause}
	dial := websocket.Dialer{HandshakeTimeout: 6 * time.Second}
	ws, resp, err := dial.DialContext(ctx, d.endpoint(streamSpec{pairs[0], 16000}), http.Header{"Authorization": {"Token " + keys.deep}})
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		return errors.New("Deepgram-Test fehlgeschlagen. Schlüssel und Zugang zum EU-Endpunkt prüfen.")
	}
	ws.Close()
	return nil
}
