package main

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"
)

func TestInstanceMutexName(t *testing.T) {
	a := instanceMutexName(filepath.Join("some", "dir", "A"))
	b := instanceMutexName(filepath.Join("some", "dir", "B"))
	if a == b {
		t.Fatalf("different folders gave the same mutex name %q", a)
	}
	if a != instanceMutexName(filepath.Join("some", "dir", "A")) {
		t.Fatalf("same folder gave different mutex names")
	}
	if strings.ContainsAny(a, "\\/") || len(a) > 200 {
		t.Fatalf("mutex name not usable as a kernel object name: %q", a)
	}
	if !strings.HasPrefix(a, "MusashiGB-") {
		t.Fatalf("mutex name has unexpected prefix: %q", a)
	}
}

func TestParseInstanceCopyData(t *testing.T) {
	// Build a COPYDATASTRUCT the way the Windows sender does and
	// check the receiver parses the ROM path back out. (The
	// cross-process SendMessage itself cannot run on Linux.)
	u16 := utf16.Encode([]rune(`C:\games\test.gb`))
	cds := copyDataStruct{
		dwData: singleInstanceCopyDataID,
		cbData: uint32(len(u16) * 2),
		lpData: unsafe.Pointer(&u16[0]),
	}
	got, ok := parseInstanceCopyData(uintptr(unsafe.Pointer(&cds)))
	if !ok || got != `C:\games\test.gb` {
		t.Fatalf("parse = %q, %v; want %q, true", got, ok, `C:\games\test.gb`)
	}
	// Wrong magic: not ours.
	cds.dwData = 0x1234
	if _, ok := parseInstanceCopyData(uintptr(unsafe.Pointer(&cds))); ok {
		t.Fatalf("wrong dwData should not parse")
	}
	// Empty payload: not ours.
	cds.dwData = singleInstanceCopyDataID
	cds.cbData = 0
	if _, ok := parseInstanceCopyData(uintptr(unsafe.Pointer(&cds))); ok {
		t.Fatalf("empty payload should not parse")
	}
	// Null lParam: not ours.
	if _, ok := parseInstanceCopyData(0); ok {
		t.Fatalf("null lParam should not parse")
	}
}

func TestAcquireInstanceMutexExclusive(t *testing.T) {
	// A temp dir stands in for an exe folder, so the name can never
	// collide with a real running instance.
	name := instanceMutexName(t.TempDir())
	rel1, busy1, err := acquireInstanceMutex(name)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	if busy1 {
		t.Fatalf("first acquire reported already running")
	}
	_, busy2, err := acquireInstanceMutex(name)
	if err != nil {
		t.Fatalf("second acquire: %v", err)
	}
	if !busy2 {
		t.Fatalf("second acquire should report already running")
	}
	rel1()
	rel3, busy3, err := acquireInstanceMutex(name)
	if err != nil {
		t.Fatalf("third acquire: %v", err)
	}
	if busy3 {
		t.Fatalf("third acquire should succeed after release")
	}
	if rel3 == nil {
		t.Fatalf("third acquire returned a nil release func")
	}
	rel3()
}
