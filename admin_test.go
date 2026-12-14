package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func (f *fixture) getPage(path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", f.server.URL+path, nil)
	if f.session != nil {
		r.AddCookie(f.session)
	}
	w := httptest.NewRecorder()
	f.server.Config.Handler.ServeHTTP(w, r)
	return w
}
func adminFixture(t *testing.T) *fixture {
	t.Helper()
	f := fixtureFor(t)
	f.app.keyPath = filepath.Join(t.TempDir(), "keys", "vault.key")
	if err := makeAdmin(f.app.db, "test"); err != nil {
		t.Fatal(err)
	}
	if f.app.valid(digest(f.session.Value)) != 0 {
		t.Fatal("old session became privileged")
	}
	res := f.post("/login", "name=test&password=fake-password")
	if res.Code != 303 {
		t.Fatal("admin login")
	}
	f.session = res.Result().Cookies()[0]
	return f
}
func (f *fixture) change(t *testing.T, fields string, status int) {
	t.Helper()
	w := f.post("/admin", "csrf="+adminCSRF(digest(f.session.Value))+"&"+fields)
	if w.Code != status {
		t.Fatalf("expected %d, got %d", status, w.Code)
	}
}
func TestProviderCheckRequiresCurrentAdminSession(t *testing.T) {
	f := adminFixture(t)
	token := digest(f.session.Value)
	uid := f.app.valid(token)
	if uid == 0 || f.post("/logout", "").Code != 303 {
		t.Fatal("logout")
	}
	for _, action := range []string{"test-google", "test-deepgram"} {
		if err := f.app.checkProvider(t.Context(), action, uid, token); err != wrongTarget {
			t.Fatal("stale session reached provider check", err)
		}
	}
}

func TestLoginAndConfirmationHaveDistinctCounters(t *testing.T) {
	f := adminFixture(t)
	for range 5 {
		if f.post("/login", "name=admin%3A1&password=wrong").Code != 401 {
			t.Fatal("login")
		}
	}
	if f.post("/login", "name=admin%3A1&password=wrong").Code != 429 || !f.app.confirmAdmin(1, "fake-password") {
		t.Fatal("login counter interferes with password confirmation")
	}
}

func TestAdminPermissionAndCSRF(t *testing.T) {
	f := fixtureFor(t)
	if f.getPage("/admin").Code != 403 || strings.Contains(f.getPage("/").Body.String(), "/admin") {
		t.Fatal("user saw admin area")
	}
	f.change(t, "action=role&id=1&admin=1&confirm=fake-password", 403)
	f.session = nil
	if f.getPage("/admin").Code != 303 || f.post("/admin", "action=create").Code != 403 {
		t.Fatal("anonymous access")
	}
	a := adminFixture(t)
	if a.post("/admin", "action=stop-all&csrf=bogus").Code != 403 {
		t.Fatal("csrf")
	}
	for _, view := range []string{"overview", "services", "settings", "sessions", "users", "usage"} {
		res := a.getPage("/admin?view=" + view)
		if res.Code != 200 || !strings.Contains(res.Body.String(), "Abmelden") || strings.Contains(res.Body.String(), a.session.Value) || strings.Contains(res.Body.String(), digest(a.session.Value)) {
			t.Fatal(view, res.Code)
		}
	}
	a.change(t, "action=lock&id=1&disabled=1", 400)
	a.change(t, "action=role&id=1&admin=0&confirm=fake-password", 400)
	a.change(t, "action=delete&id=1&name=test&confirm=fake-password", 400)
	if !a.app.isAdmin(1) {
		t.Fatal("self lockout")
	}
}

func TestAdminManageAccounts(t *testing.T) {
	f := adminFixture(t)
	f.change(t, "action=create&name=guest&password=short", 400)
	f.change(t, "action=create&name=guest&password=temporary-pass", 303)
	f.change(t, "action=edit&id=2&name=guest2&limit=13", 303)
	var n int
	if err := f.app.db.QueryRow("SELECT daily_minutes FROM users WHERE name='guest2'").Scan(&n); err != nil || n != 13 {
		t.Fatal("limit")
	}
	login := f.post("/login", "name=guest2&password=temporary-pass")
	if login.Code != 303 {
		t.Fatal("guest login")
	}
	session := digest(login.Result().Cookies()[0].Value)
	f.change(t, "action=lock&id=2&disabled=1", 303)
	if f.app.valid(session) != 0 || f.post("/login", "name=guest2&password=temporary-pass").Code != 401 {
		t.Fatal("locked user")
	}
	f.change(t, "action=lock&id=2&disabled=0", 303)
	f.change(t, "action=password&id=2&password=another-secret&confirm=wrong", 400)
	f.change(t, "action=password&id=2&password=another-secret&confirm=fake-password", 303)
	if f.post("/login", "name=guest2&password=temporary-pass").Code != 401 || f.post("/login", "name=guest2&password=another-secret").Code != 303 {
		t.Fatal("password reset")
	}
	f.change(t, "action=role&id=2&admin=1&confirm=fake-password", 303)
	if !f.app.isAdmin(2) {
		t.Fatal("role")
	}
	f.change(t, "action=delete&id=2&name=guest2&confirm=fake-password", 303)
	if f.app.isAdmin(2) {
		t.Fatal("delete")
	}
}

func TestAdminSessionStopsAudio(t *testing.T) {
	f := adminFixture(t)
	_, s := f.connect(t)
	f.change(t, "action=session&session="+digest("revoke/"+digest(f.session.Value)), 303)
	receive(t, s.stopped)
	if f.app.valid(digest(f.session.Value)) != 0 {
		t.Fatal("session still valid")
	}
}

func TestAdminSettingsAndPause(t *testing.T) {
	f := adminFixture(t)
	_, s := f.connect(t)
	const common = "action=settings&minutes=12&daily=41&order=ru-de&mode="
	f.change(t, common+"demo", 400)
	f.change(t, common+"demo&paused=on", 303)
	receive(t, s.stopped)
	ws, _, err := f.dial(f.server.URL, f.session.Value)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	read(t, ws, "error")
	page := f.getPage("/").Body.String()
	if !strings.Contains(page, "Wartungsarbeiten") || !strings.Contains(page, `data-reversed="true"`) {
		t.Fatal("maintenance display")
	}
	f.change(t, common+"table", 400)
	f.change(t, "action=settings&minutes=0&daily=1&mode=demo", 400)
	copy := newApp(f.app.config, f.app.db)
	if err := copy.loadSettings(); err != nil || !copy.paused || !copy.reversed || copy.daily != 41*60 {
		t.Fatal("persisted settings", err)
	}
}

func TestAdminVaultAndMode(t *testing.T) {
	f := adminFixture(t)
	const key = "local-fixture-never-send"
	const base = "action=secret&provider=deepgram&confirm=fake-password&operation="
	f.change(t, base+"replace&key="+url.QueryEscape(key), 303)
	var encrypted []byte
	if err := f.app.db.QueryRow("SELECT encrypted FROM credentials WHERE provider='deepgram'").Scan(&encrypted); err != nil || len(encrypted) < 32 || bytes.Contains(encrypted, []byte(key)) {
		t.Fatal("not encrypted")
	}
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	blob, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "fixture@example.invalid", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for name, value := range map[string]string{"csrf": adminCSRF(digest(f.session.Value)), "action": "secret", "provider": "google", "operation": "replace", "project": "fixture", "confirm": "fake-password"} {
		writer.WriteField(name, value)
	}
	part, err := writer.CreateFormFile("json", "test.json")
	if err != nil {
		t.Fatal(err)
	}
	part.Write(blob)
	writer.Close()
	r := httptest.NewRequest("POST", f.server.URL+"/admin", &buf)
	r.AddCookie(f.session)
	r.Header.Set("Origin", f.server.URL)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	f.server.Config.Handler.ServeHTTP(w, r)
	if w.Code != http.StatusSeeOther {
		t.Fatal("upload", w.Code)
	}
	a := newApp(f.app.config, f.app.db)
	a.keyPath = f.app.keyPath
	if err := a.loadSettings(); err != nil || !bytes.Equal(a.keys.google, blob) || a.keys.deep != key {
		t.Fatal("reload", err)
	}
	if _, _, err := a.keys.adapters("table", "https://example.org", 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.keys.adapters("live", localOrigin, 0); err == nil {
		t.Fatal("http live")
	}
	page := f.getPage("/admin?view=services").Body.String()
	if strings.Contains(page, key) || strings.Contains(page, "PRIVATE KEY") || strings.Contains(page, "fixture@example.invalid") {
		t.Fatal("secret visible")
	}
	a.keyPath = filepath.Join(t.TempDir(), "missing.key")
	if err := a.loadSettings(); err == nil {
		t.Fatal("missing vault accepted")
	}
	f.change(t, base+"disable", 303)
	if f.app.keys.deep != "" {
		t.Fatal("disable")
	}
	t.Setenv("DEEPGRAM_API_KEY", "other-fake-service-key")
	f.change(t, base+"environment", 303)
	if f.app.keys.deep != "other-fake-service-key" {
		t.Fatal("reset")
	}
}

func TestExistingDatabaseMigration(t *testing.T) {
	file := filepath.Join(t.TempDir(), "previous.db")
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE users(id INTEGER PRIMARY KEY,name TEXT UNIQUE NOT NULL,salt BLOB NOT NULL,hash BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if err = createUser(db, "existing", []byte("existing-test")); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = openDB(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM users WHERE name='existing' AND admin=0 AND disabled=0").Scan(&count); err != nil || count != 1 {
		t.Fatal("migration")
	}
}
