//go:build !windows

package main

import "errors"

func platformCommand(args []string) (bool, error) {
	if len(args) > 0 && (args[0] == "--service" || args[0] == "--configure-service") {
		return true, errors.New("Windows service commands are available only on Windows")
	}
	return false, nil
}

func acquireDataDirectory(string) (func(), error) { return func() {}, nil }
