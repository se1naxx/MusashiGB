//go:build windows

package main

import (
	"strings"
	"testing"
)

// TestDS4SendRumbleUSBBadPath checks the v0.7.16 diagnostic return of
// ds4SendRumbleUSB: a path that cannot be opened must report failure
// and name the Win32 call that failed (CreateFileW) instead of
// failing silently. The device is never opened, so this is safe to
// run on any Windows machine; it cannot run on Linux (Windows-only
// file, like dumper_test.go — compile is checked with
// GOOS=windows go test -c).
func TestDS4SendRumbleUSBBadPath(t *testing.T) {
	ok, detail := ds4SendRumbleUSB(`\\?\hid#nonexistent-device#0000`, 3)
	if ok {
		t.Fatalf("ds4SendRumbleUSB(bogus path) = ok, want failure")
	}
	if detail == "" {
		t.Fatalf("ds4SendRumbleUSB(bogus path) returned no failure detail")
	}
	if !strings.Contains(detail, "CreateFileW") {
		t.Fatalf("ds4SendRumbleUSB(bogus path) detail = %q, want it to name CreateFileW", detail)
	}
	if !strings.Contains(detail, "err=") {
		t.Fatalf("ds4SendRumbleUSB(bogus path) detail = %q, want a GetLastError code (err=N)", detail)
	}
}
