//go:build !linux

package main

// Only the tests of this package run on other systems; main refuses.
func adoptOrphans() error { return nil }

func childLeft() bool { return false }
