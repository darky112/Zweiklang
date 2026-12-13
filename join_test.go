package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The guest page must never look like a signed-in page.
func TestJoinPageIsAnonymous(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := newApp(config{origin: localOrigin, mode: "demo"}, db).routes()
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", localOrigin+path, nil))
		return w.Code, w.Body.String()
	}
	code, body := get("/join")
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	for _, signedOnly := range []string{"/web/app.js", "/logout", `href="/admin"`, `action="/login"`, `id="password"`} {
		if strings.Contains(body, signedOnly) {
			t.Fatalf("join page contains %q", signedOnly)
		}
	}
	for _, guestOnly := range []string{"/web/guest.js", `id="join"`, `id="name"`, `id="pairs"`} {
		if !strings.Contains(body, guestOnly) {
			t.Fatalf("join page lacks %q", guestOnly)
		}
	}
	if code, _ := get("/web/guest.js"); code != 200 {
		t.Fatalf("guest.js status %d", code)
	}
	// The sign-in page must not load the guest script.
	if _, body := get("/"); strings.Contains(body, "/web/guest.js") {
		t.Fatal("login page loads guest.js")
	}
}
