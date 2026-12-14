package main

import (
	"embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// This bundle is separate from the public web assets. No checkout or deployment
// credentials are needed in the web service's working directory.
//
//go:embed deploy/modal_setup.py separator/modal_app.py separator/requirements.txt separator/worker.py separator/gpu_socket.py
var installer embed.FS

func setupModal(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--connect-only" {
		return errors.New("Aufruf: translater setup-modal [--connect-only]")
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return errors.New("Bitte im Root-SSH-Terminal auf dem Ubuntu-VPS ausführen.")
	}
	dir, err := os.MkdirTemp("/run", "zweiklang-modal-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.CopyFS(dir, installer); err != nil {
		return err
	}
	// The unprivileged transient service must be able to read these five
	// public source files even with a restrictive umask on the invoking shell.
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0755)
		}
		return os.Chmod(path, 0644)
	}); err != nil {
		return err
	}
	cmd := exec.Command("/usr/bin/python3", append([]string{"-I", "-B", filepath.Join(dir, "deploy", "modal_setup.py")}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8", "TERM=xterm"}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if cmd.Run() != nil {
		return errors.New("Modal-Einrichtung nicht abgeschlossen.")
	}
	return nil
}
