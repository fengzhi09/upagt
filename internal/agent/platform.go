package agent

import "runtime"

// runtimeGOOS and runtimeGOARCH exist so tests can reason about the platform
// helpers without importing runtime everywhere. They are variables so a test
// can pretend to run on another platform.
var (
	runtimeGOOS   = func() string { return runtime.GOOS }
	runtimeGOARCH = func() string { return runtime.GOARCH }
)
