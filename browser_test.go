package main

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Optional end-to-end check using a temporary SQLite database, never the configured DB.
func TestBrowser(t *testing.T) {
	if os.Getenv("BROWSER_TEST") != "1" {
		t.Skip("set BROWSER_TEST=1 with playwright-core and Chrome installed")
	}
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = createUser(db, "browser", []byte("temporary-fixture")); err != nil {
		t.Fatal(err)
	}
	if err = makeAdmin(db, "browser"); err != nil {
		t.Fatal(err)
	}
	a := newApp(config{mode: "demo", duration: time.Minute, daily: 60}, db)
	a.keyPath = t.TempDir() + "/test.key"
	server := httptest.NewUnstartedServer(nil)
	a.origin = "http://" + server.Listener.Addr().String()
	server.Config.Handler = a.routes()
	server.Start()
	defer server.Close()
	cmd := exec.Command("node", "tests/browser.cjs", a.origin)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
