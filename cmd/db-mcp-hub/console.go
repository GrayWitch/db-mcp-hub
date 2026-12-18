//go:build !windows || !desktop

package main

func useTray(bool) bool { return false }

func prepareConsole()                          {}
func showError(string)                         {}
func startTray(string, func()) (func(), error) { return func() {}, nil }
