package agent

import "runtime"

// runtimeGOOS and runtimeGOARCH exist so tests can reason about the platform
// helpers without importing runtime everywhere.
func runtimeGOOS() string   { return runtime.GOOS }
func runtimeGOARCH() string { return runtime.GOARCH }
