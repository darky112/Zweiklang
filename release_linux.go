//go:build linux

package main

import (
	"os"
	"syscall"
)

// Each stream holds a separate shared flock. The updater can take its
// exclusive lock only between conversations, including during a restart.
func holdRelease() (func(), error) {
	path := os.Getenv("STREAM_LOCK_FILE")
	if path == "" {
		return func() {}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
