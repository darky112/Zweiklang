package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthCheck(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := newApp(config{origin: localOrigin, mode: "demo"}, db).routes()
	check := func(origin string, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", origin+"/healthz", nil))
		if w.Code != code || (code != 403 && w.Body.Len() != 0) {
			t.Fatalf("status %d", w.Code)
		}
	}
	check(localOrigin, 204)
	check("https://example.org", 403)
	db.Close()
	check(localOrigin, 503)
}

func TestLocalDemoLoginAddress(t *testing.T) {
	t.Setenv("ORIGIN", "")
	t.Setenv("MODE", "")
	c, err := configuration()
	if err != nil {
		t.Fatal(err)
	}
	handler := newApp(c, nil).routes()
	for _, method := range []string{"GET", "HEAD"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, "http://127.0.0.1:8080/?next=https://example.org", nil))
		if w.Code != http.StatusFound || w.Header().Get("Location") != "http://localhost:8080/" {
			t.Fatalf("%s returned %d, location %q", method, w.Code, w.Header().Get("Location"))
		}
		login := httptest.NewRecorder()
		handler.ServeHTTP(login, httptest.NewRequest("GET", w.Header().Get("Location"), nil))
		if login.Code != 200 || !strings.Contains(login.Body.String(), `action="/login"`) {
			t.Fatal("login form missing")
		}
	}
}

func TestLocalRedirectIsRestricted(t *testing.T) {
	for _, tc := range []struct{ mode, origin, method, target string }{
		{"demo", localOrigin, "POST", "http://127.0.0.1:8080/login"},
		{"demo", localOrigin, "GET", "http://127.0.0.1:8080/stream"},
		{"demo", localOrigin, "GET", "http://example.org:8080/"},
		{"demo", "https://example.org", "GET", "http://127.0.0.1:8080/"},
		{"live", "https://example.org", "GET", "http://127.0.0.1:8080/"},
	} {
		w := httptest.NewRecorder()
		handler := newApp(config{mode: tc.mode, origin: tc.origin}, nil).routes()
		r := httptest.NewRequest(tc.method, tc.target, nil)
		r.Header.Set("Origin", tc.origin)
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("%+v: got %d", tc, w.Code)
		}
	}
}
