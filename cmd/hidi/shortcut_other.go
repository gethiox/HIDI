//go:build !linux

package main

// placeShortcut does nothing: desktop entries are Linux's.
func placeShortcut() error { return nil }
