package main

import (
	"bytes"
	"crypto/subtle"
	"database/sql"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

type accountView struct {
	ID                                  int64
	Name                                string
	Admin, Disabled, Current, Streaming bool
	Seats, Waiting, Consumed            int
	Check                               bool
	Limit, Used, Week, Sessions         int
}
type sessionView struct {
	ID, Name, Expires  string
	Current, Streaming bool
}
type changeView struct{ At, Actor, Action, Target string }
type dailyView struct {
	Label            string
	Seconds, Percent int
}

type adminView struct {
	Reports              []performance
	GPUSeconds, GPULimit int
	GPUName              string
	GPUBusy              bool
	GPU                  bool
	options
	Page, CSRF, Name, Origin, ModeLabel, Notice, Problem string
	DeepSource, GoogleSource, Project                    string
	DeepReady, GoogleReady, HTTPS, Socket                bool
	Users                                                []accountView
	Sessions                                             []sessionView
	Changes                                              []changeView
	Days                                                 []dailyView
	Audio, Chars                                         int64
	Today, Week, Active, Enabled                         int
	Version                                              string
}

func durationLabel(sec int) string {
	if sec < 60 {
		return fmt.Sprintf("%d s", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%d min %02d s", sec/60, sec%60)
	}
	return fmt.Sprintf("%d h %02d min", sec/3600, sec%3600/60)
}

var adminTemplate = template.Must(template.New("admin.html").Funcs(template.FuncMap{"duration": durationLabel}).ParseFS(assets, "web/admin.html"))

func (a *app) isAdmin(uid int64) bool {
	var admin bool
	return a.db.QueryRow("SELECT admin FROM users WHERE id=? AND disabled=0", uid).Scan(&admin) == nil && admin
}

// Derive a form token distinct from both the cookie and the stored digest.
func adminCSRF(token string) string { return digest("zweiklang/admin/" + token) }
func adminSection(r *http.Request) string {
	switch v := r.URL.Query().Get("view"); v {
	case "users", "sessions", "services", "settings", "usage":
		return v
	}
	return "overview"
}

func (a *app) adminPage(w http.ResponseWriter, r *http.Request) {
	uid, token, ok := a.session(r)
	if !ok {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !a.isAdmin(uid) {
		http.Error(w, "Nur für Administratoren", http.StatusForbidden)
		return
	}
	a.showAdmin(w, r, uid, token, "")
}

var notices = map[string]string{
	"saved":   "Änderungen gespeichert.",
	"revoked": "Sitzungen wurden beendet.",
	"stopped": "Aufnahme beendet.",
	"created": "Konto angelegt.",
	"deleted": "Konto und zugehörige Nutzungsdaten gelöscht.",
	"tested":  "Verbindungstest erfolgreich.",
}

func (a *app) showAdmin(w http.ResponseWriter, r *http.Request, uid int64, token, problem string) {
	v := adminView{Page: adminSection(r), CSRF: adminCSRF(token), Origin: a.origin, Notice: notices[r.URL.Query().Get("ok")], Problem: problem, Version: buildVersion}
	if problem != "" {
		v.Notice = ""
	}
	if err := a.overview(&v, uid, token); err != nil {
		http.Error(w, "Administration nicht verfügbar. Bitte neu anmelden.", http.StatusForbidden)
		return
	}
	var html bytes.Buffer
	if err := adminTemplate.Execute(&html, v); err != nil {
		http.Error(w, "Fehler beim Laden", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if problem != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	_, _ = w.Write(html.Bytes())
}

func (a *app) overview(v *adminView, uid int64, token string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.valid(token) != uid || !a.isAdmin(uid) {
		return sql.ErrNoRows
	}
	v.options = a.options()
	v.GPU = modalEnabled()
	v.GPUBusy = a.gpuBusy
	v.GPUName = a.gpuName
	v.GPULimit = gpuLimit()
	if err := a.db.QueryRow("SELECT coalesce((SELECT seconds FROM gpu_usage WHERE month=?),0)", usageDay()[:7]).Scan(&v.GPUSeconds); err != nil {
		return err
	}
	v.ModeLabel = map[string]string{"live": "Live", "table": "Lokale Stimmtrennung", "demo": "Demo"}[a.mode]
	u, _ := url.Parse(a.origin)
	v.HTTPS = u.Scheme == "https"
	v.Project = a.keys.project
	v.DeepSource, v.GoogleSource = a.keys.deepSource, a.keys.googleSource
	v.DeepReady = validDeepKey(a.keys.deep)
	if len(a.keys.google) > 0 {
		_, err := googleFromJSON(a.keys.google, a.keys.project)
		v.GoogleReady = err == nil
	}
	if st, err := os.Stat(separatorSocket); err == nil {
		v.Socket = st.Mode()&os.ModeSocket != 0
	}
	v.Active = len(a.active)
	now := time.Now().UTC()
	today := now.Format(time.DateOnly)
	first := now.AddDate(0, 0, -6).Format(time.DateOnly)
	rows, err := a.db.Query(`SELECT u.id,u.name,u.admin,u.disabled,u.daily_minutes,
 COALESCE(SUM(CASE WHEN d.day=? THEN d.seconds ELSE 0 END),0),COALESCE(SUM(d.seconds),0),
 (SELECT count(*) FROM sessions WHERE uid=u.id AND expires>?), coalesce((SELECT credited FROM meters WHERE uid=u.id AND day=?),0)
 FROM users u LEFT JOIN usage d ON d.uid=u.id AND d.day BETWEEN ? AND ?
 GROUP BY u.id ORDER BY u.name COLLATE NOCASE`, today, now.Unix(), today, first, today)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var user accountView
		if err := rows.Scan(&user.ID, &user.Name, &user.Admin, &user.Disabled, &user.Limit, &user.Used, &user.Week, &user.Sessions, &user.Consumed); err != nil {
			return err
		}
		if user.ID == uid {
			v.Name = user.Name
			user.Current = true
		}
		user.Consumed = user.Used - user.Consumed
		if stream := a.active[user.ID]; stream != nil {
			user.Streaming = true
			if room := stream.room; room != nil {
				room.mu.Lock()
				user.Seats, user.Waiting = room.counts()
				user.Check = room.check
				room.mu.Unlock()
			}
		}
		if !user.Disabled {
			v.Enabled++
		}
		v.Today += user.Used
		v.Week += user.Week
		v.Users = append(v.Users, user)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = a.db.Query("SELECT digest,uid,name,expires FROM sessions JOIN users ON users.id=uid WHERE expires>? ORDER BY expires DESC", now.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var s sessionView
		var id, expires int64
		var key string
		if err = rows.Scan(&key, &id, &s.Name, &expires); err != nil {
			return err
		}
		s.Current = token == key
		s.Streaming = a.active[id] != nil && a.active[id].token == key
		s.ID = digest("revoke/" + key)
		s.Expires = time.Unix(expires, 0).UTC().Format("02.01. · 15:04")
		v.Sessions = append(v.Sessions, s)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if v.Page != "overview" && v.Page != "usage" {
		return nil
	}
	if err = a.db.QueryRow("SELECT coalesce(sum(audio),0),coalesce(sum(chars),0) FROM meters WHERE day BETWEEN ? AND ?", first, today).Scan(&v.Audio, &v.Chars); err != nil {
		return err
	}
	if v.Page == "usage" {
		if err := v.loadPerformance(a.db); err != nil {
			return err
		}
	}
	peak := 1
	for i := -6; i <= 0; i++ {
		day := now.AddDate(0, 0, i)
		d := dailyView{Label: day.Format("02.01.")}
		if err = a.db.QueryRow("SELECT COALESCE(sum(seconds),0) FROM usage WHERE day=?", day.Format(time.DateOnly)).Scan(&d.Seconds); err != nil {
			return err
		}
		peak = max(peak, d.Seconds)
		v.Days = append(v.Days, d)
	}
	for i := range v.Days {
		v.Days[i].Percent = 100 * v.Days[i].Seconds / peak
	}
	rows, err = a.db.Query(`SELECT c.ts,coalesce(a.name,'Gelöscht'),c.action,coalesce(t.name,'')
 FROM changes c LEFT JOIN users a ON c.actor=a.id LEFT JOIN users t ON c.target=t.id ORDER BY c.id DESC LIMIT 20`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var change changeView
		var ts int64
		if err = rows.Scan(&ts, &change.Actor, &change.Action, &change.Target); err != nil {
			return err
		}
		change.At = time.Unix(ts, 0).UTC().Format("02.01. · 15:04")
		v.Changes = append(v.Changes, change)
	}
	return rows.Err()
}

func redirectAdmin(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/admin?view="+adminSection(r)+"&ok="+url.QueryEscape(msg), http.StatusSeeOther)
}
func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}
func (a *app) adminPost(w http.ResponseWriter, r *http.Request) {
	uid, token, ok := a.session(r)
	if !ok || !a.isAdmin(uid) {
		http.Error(w, "Zugriff verweigert", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 96<<10)
	if r.Header.Get("Content-Type") == "application/x-www-form-urlencoded" {
		if r.ParseForm() != nil {
			http.Error(w, "Eingabe ungültig", 400)
			return
		}
	} else {
		if r.ParseMultipartForm(128<<10) != nil {
			http.Error(w, "Datei zu groß oder ungültig", 400)
			return
		}
		defer r.MultipartForm.RemoveAll()
	}
	if subtle.ConstantTimeCompare([]byte(adminCSRF(token)), []byte(r.PostForm.Get("csrf"))) != 1 {
		http.Error(w, "Bitte Seite neu laden", 403)
		return
	}
	action := r.PostForm.Get("action")
	switch action {
	case "test-deepgram", "test-google":
		if err := a.checkProvider(r.Context(), action, uid, token); err != nil {
			a.showAdmin(w, r, uid, token, err.Error())
			return
		}
		redirectAdmin(w, r, "tested")
		return
	case "secret", "delete", "password", "role", "reset":
		if !a.confirmAdmin(uid, r.PostForm.Get("confirm")) {
			a.showAdmin(w, r, uid, token, "Admin-Passwort falsch oder zu viele Versuche. Bitte erneut prüfen.")
			return
		}
	}
	message, err := a.modify(uid, token, r)
	if err != nil {
		a.showAdmin(w, r, uid, token, err.Error())
		return
	}
	if a.valid(token) != uid {
		setCookie(w, "", -1)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	redirectAdmin(w, r, message)
}

func (a *app) confirmAdmin(uid int64, password string) bool {
	var salt, hash []byte
	if !a.gate.begin(fmt.Sprintf("admin:%d", uid)) {
		return false
	}
	defer a.gate.done()
	if a.db.QueryRow("SELECT salt,hash FROM users WHERE id=? AND admin=1 AND disabled=0", uid).Scan(&salt, &hash) != nil {
		return false
	}
	return subtle.ConstantTimeCompare(derive([]byte(password), salt), hash) == 1
}
