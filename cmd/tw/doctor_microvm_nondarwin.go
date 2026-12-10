//go:build !darwin

package main

import "runtime"

// doctorMacHost: macOS only (doctor_microvm_darwin.go).
func doctorMacHost(func(string, func() (string, string, string)), *state) {}

// microVMOffWhy is why this host has no microVM tier, for the containers
// row: on Linux, doctorMicroVM's reason ("" when it is ok); elsewhere
// there is no tier to have.
func microVMOffWhy(s *state) (string, string) {
	if runtime.GOOS == "linux" {
		if st, d, fix := doctorMicroVM(s); st != "ok" {
			return d, fix
		}
	}
	return "", ""
}
