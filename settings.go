package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Only the web-managed overrides are stored in SQLite. Never copy secrets from
// the process environment into preferences, HTTP responses, or the audit trail.
type providerKeys struct {
	deep, project            string
	google                   []byte
	deepSource, googleSource string
}

type options struct {
	Mode             string
	Minutes, Daily   int
	Paused, Reversed bool
	PauseMS          int
	NoiseStrength    int
}

func (a *app) options() options {
	return options{a.mode, int(a.duration / time.Minute), a.daily / 60, a.paused, a.reversed, a.pauseMS, a.noiseStrength}
}

func (k providerKeys) adapters(mode, origin string, pause int) (Transcriber, Translator, error) {
	if mode == "demo" {
		return demo{}, demo{}, nil
	}
	if mode != "live" && mode != "table" || !strings.HasPrefix(origin, "https://") {
		return nil, nil, errors.New("Live-Betrieb erfordert eine HTTPS-Adresse auf dem Server.")
	}
	if !validDeepKey(k.deep) {
		return nil, nil, errors.New("Bitte zuerst den Deepgram-Schlüssel hinterlegen.")
	}
	g, err := googleFromJSON(k.google, k.project)
	if err != nil {
		return nil, nil, errors.New("Bitte zuerst Google-Projekt und Dienstkonto einrichten.")
	}
	if mode == "table" {
		return tableTranscriber{next: deepgram{pauseMS: pause, key: k.deep, multichannel: true}, dial: dialSeparator}, g, nil
	}
	return deepgram{pauseMS: pause, key: k.deep}, g, nil
}

func validDeepKey(key string) bool {
	if len(key) < 12 || len(key) > 512 {
		return false
	}
	for _, ch := range key {
		if ch < 33 || ch > 126 {
			return false
		}
	}
	return true
}

func (a *app) applyOptions(o options, keys providerKeys, t Transcriber, m Translator) {
	a.mode = o.Mode
	a.pauseMS = o.PauseMS
	a.noiseStrength = o.NoiseStrength
	a.duration = time.Duration(o.Minutes) * time.Minute
	a.daily = o.Daily * 60
	a.paused = o.Paused
	a.reversed = o.Reversed
	a.keys = keys
	a.stt, a.mt = t, m
}

func (a *app) loadSettings() error {
	o := a.options()
	if err := a.db.QueryRow("SELECT coalesce((SELECT strength FROM noise_profile WHERE id=1),0)").Scan(&o.NoiseStrength); err != nil {
		return storageError
	}
	if err := a.db.QueryRow("SELECT coalesce((SELECT ms FROM speech_profile WHERE id=1),0)").Scan(&o.PauseMS); err != nil {
		return storageError
	}
	err := a.db.QueryRow("SELECT mode,minutes,daily,paused,reversed FROM preferences WHERE id=1").Scan(&o.Mode, &o.Minutes, &o.Daily, &o.Paused, &o.Reversed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) || !o.valid() {
		return errors.New("Betriebseinstellungen ungültig")
	}
	var keys providerKeys
	for _, provider := range []string{"deepgram", "google"} {
		var blob []byte
		err = a.db.QueryRow("SELECT encrypted FROM credentials WHERE provider=?", provider).Scan(&blob)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			keys.environment(provider)
		case err != nil:
			return storageError
		case len(blob) == 0:
			keys.disable(provider)
		default:
			aead, err := a.vault(false)
			if err != nil {
				return vaultError
			}
			raw, err := aead.Open(nil, nil, blob, []byte(provider))
			if err != nil {
				return vaultError
			}
			var s secret
			if json.Unmarshal(raw, &s) != nil || keys.set(provider, s) != nil {
				return vaultError
			}
		}
	}
	stt, mt, err := keys.adapters(o.Mode, a.origin, o.PauseMS)
	if err != nil {
		return err
	}
	a.applyOptions(o, keys, stt, mt)
	return nil
}

func (o options) valid() bool {
	return o.NoiseStrength >= 0 && o.NoiseStrength <= 2 && (o.PauseMS == 0 || o.PauseMS == 400 || o.PauseMS == 800 || o.PauseMS == 1200) && (o.Mode == "demo" || o.Mode == "live" || o.Mode == "table") && o.Minutes >= 1 && o.Minutes <= 120 && o.Daily >= 1 && o.Daily <= 1440
}

const (
	managed        = "Adminbereich"
	serverSource   = "Server"
	disabledSource = "Deaktiviert"
)

type secret struct {
	Key, Project string
	JSON         []byte
}

func (k *providerKeys) disable(provider string) {
	if provider == "deepgram" {
		k.deep, k.deepSource = "", disabledSource
		return
	}
	k.project, k.google, k.googleSource = "", nil, disabledSource
}

func (k *providerKeys) environment(provider string) {
	if provider == "deepgram" {
		k.deep, k.deepSource = os.Getenv("DEEPGRAM_API_KEY"), serverSource
		return
	}
	k.project, k.googleSource = os.Getenv("GOOGLE_PROJECT_ID"), serverSource
	k.google = nil
	if k.project != "" {
		k.google, _ = os.ReadFile(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS"))
	}
}

func (k *providerKeys) set(provider string, s secret) error {
	switch provider {
	case "deepgram":
		if !validDeepKey(s.Key) {
			return errors.New("Deepgram-Schlüssel prüfen. Erwartet werden 12 bis 512 Zeichen ohne Leerzeichen.")
		}
		k.deep, k.deepSource = s.Key, managed
	case "google":
		if _, err := googleFromJSON(s.JSON, s.Project); err != nil {
			return errors.New("Google-Projekt-ID oder Dienstkonto-JSON ungültig. Eine RSA-Schlüsseldatei im PKCS#8-Format wird benötigt.")
		}
		k.project, k.google, k.googleSource = s.Project, s.JSON, managed
	default:
		return storageError
	}
	return nil
}

var vaultError = errors.New("Schlüsseldatei fehlt oder passt nicht zur Datenbank. Bitte VAULT_KEY_FILE und Dateirechte prüfen.")
var storageError = errors.New("Speichern fehlgeschlagen. Bitte Datenbank und Dateirechte prüfen.")

func vaultPath() string {
	if path := os.Getenv("VAULT_KEY_FILE"); path != "" {
		return path
	}
	dir, err := os.UserConfigDir()
	if runtime.GOOS == "windows" {
		dir, err = os.UserCacheDir()
	}
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "zweiklang", "vault.key")
}

func (a *app) vault(create bool) (cipher.AEAD, error) {
	if a.keyPath == "" {
		return nil, vaultError
	}
	key, err := os.ReadFile(a.keyPath)
	if create && errors.Is(err, os.ErrNotExist) {
		// A lost key must never be replaced while encrypted rows still exist.
		var count int
		if a.db.QueryRow("SELECT count(*) FROM credentials WHERE length(encrypted)>0").Scan(&count) != nil || count != 0 {
			return nil, vaultError
		}
		if err = os.MkdirAll(filepath.Dir(a.keyPath), 0700); err != nil {
			return nil, vaultError
		}
		key = make([]byte, 32)
		rand.Read(key)
		f, err := os.OpenFile(a.keyPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return nil, vaultError
		}
		_, writeErr := f.Write(key)
		if f.Close() != nil || writeErr != nil {
			return nil, vaultError
		}
	} else if err != nil || len(key) != 32 {
		return nil, vaultError
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, vaultError
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (a *app) seal(provider string, s secret) ([]byte, error) {
	box, err := a.vault(true)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return nil, vaultError
	}
	return box.Seal(nil, nil, data, []byte(provider)), nil
}
