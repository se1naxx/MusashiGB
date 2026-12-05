//go:build linux

package main

// End-to-end serial test over a Linux pty pair (no dumper hardware
// needed). The Python driver tests/dump_fake_device.py creates the
// pty, plays the CheapDumperJP device on the master side, and runs
// this test with DUMP_PTY_SLAVE pointing at the slave side.
//
//   python3 tests/dump_fake_device.py ok     # full dump
//   python3 tests/dump_fake_device.py stall  # device goes silent, Go cancels
//
// Skipped when DUMP_PTY_SLAVE is unset, so plain `go test` is unaffected.

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"go.bug.st/serial"
)

func TestRunDumpSessionPTY(t *testing.T) {
	slave := os.Getenv("DUMP_PTY_SLAVE")
	if slave == "" {
		t.Skip("DUMP_PTY_SLAVE not set (run tests/dump_fake_device.py)")
	}
	mode := os.Getenv("DUMP_PTY_MODE")
	if mode == "stall" {
		oldStall, oldOverall := dumpStallTimeout, dumpOverallTimeout
		dumpStallTimeout, dumpOverallTimeout = time.Second, 5*time.Second
		defer func() { dumpStallTimeout, dumpOverallTimeout = oldStall, oldOverall }()
	}
	port, err := serial.Open(slave, &serial.Mode{
		BaudRate: dumpBaud, DataBits: 8,
		Parity: serial.NoParity, StopBits: serial.OneStopBit,
	})
	if err != nil {
		t.Fatalf("open %s: %v", slave, err)
	}
	defer port.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if mode == "stall" {
		go func() {
			time.Sleep(300 * time.Millisecond)
			cancel()
		}()
	}
	var received, total int
	var logs []string
	got, err := runDumpSession(ctx, port, dumpCallbacks{
		onProgress: func(r, tot int) { received, total = r, tot },
		onLog:      func(line string) { logs = append(logs, line) },
	})
	if mode == "stall" {
		if !errors.Is(err, errDumpCancelled) {
			t.Fatalf("stall mode: expected errDumpCancelled, got %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	if err := validateGBHeader(got); err != nil {
		t.Fatalf("dumped ROM invalid: %v", err)
	}
	if title := gbTitle(got); title != "PTYTEST" {
		t.Fatalf("title = %q, want PTYTEST", title)
	}
	if received != len(got) || total != len(got) {
		t.Fatalf("progress %d/%d, rom %d bytes", received, total, len(got))
	}
	if len(logs) == 0 {
		t.Fatal("no LOG lines received from the fake device")
	}
}
