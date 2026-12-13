//go:build !linux

package main

func holdRelease() (func(), error) {
	return func() {}, nil
}
