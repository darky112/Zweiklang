package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPageShowsVersion(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	w := httptest.NewRecorder()
	newApp(config{origin: localOrigin, mode: "demo"}, db).routes().ServeHTTP(w, httptest.NewRequest("GET", localOrigin+"/", nil))
	body := w.Body.String()
	i := strings.Index(body, `class="version"`)
	if i < 0 || !strings.Contains(body[i:], "v"+release) {
		t.Fatal("version badge missing")
	}
	t.Log(body[i:min(len(body), i+60)])
}
