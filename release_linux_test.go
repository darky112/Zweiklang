package main

import (
	"os"
	"syscall"
	"testing"
)

func TestDeploymentWaitsForEveryStream(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "streams")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	t.Setenv("STREAM_LOCK_FILE", f.Name())
	first, err := holdRelease()
	if err != nil {
		t.Fatal(err)
	}
	second, err := holdRelease()
	if err != nil {
		t.Fatal(err)
	}
	first()
	lock := func() error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
	if lock() == nil {
		t.Fatal("deployment during active call")
	}
	second()
	if err := lock(); err != nil {
		t.Fatal(err)
	}
	if unlock, err := holdRelease(); err == nil {
		unlock()
		t.Fatal("stream during deployment")
	}
}
