//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

const appVersion = "0.8.7.5a"

var (
	logFile *os.File
	logMu   sync.Mutex
)

// openLog starts logs/musashigb.log (the previous run is kept as musashigb.prev.log) and routes Go's
// fatal crash output into it, so a crash leaves a trace even though the app has no console.
func openLog() {
	dir := filepath.Join(app.exeDir, "logs")
	os.MkdirAll(dir, 0755)
	cur := filepath.Join(dir, "musashigb.log")
	prev := filepath.Join(dir, "musashigb.prev.log")
	os.Remove(prev)
	// Rotation can fail when another MusashiGB instance is running:
	// on Windows the open log file cannot be renamed. The
	// single-instance guard (singleinstance.go) normally prevents
	// a second instance of the same folder, but the per-PID
	// fallback stays as a safety net (a different folder's
	// instance, or a guard bypass). A missing current log (first
	// run) is not a failure -- only a real rotation error triggers
	// the fallback.
	if err := os.Rename(cur, prev); err != nil && !os.IsNotExist(err) {
		cur = filepath.Join(dir, fmt.Sprintf("musashigb-%d.log", os.Getpid()))
	}
	f, err := os.Create(cur)
	if err != nil {
		return
	}
	logFile = f
	debug.SetCrashOutput(f, debug.CrashOptions{})
	logf("MusashiGB %s started (%s/%s, %s)", appVersion, runtime.GOOS, runtime.GOARCH, runtime.Version())
	logf("folder: %s", app.exeDir)
}

// logf writes one timestamped line. The PID is included so two
// concurrent instances sharing the log directory (see openLog) can
// be told apart -- the 21:35:12 exit line in the 21:35:10 session
// file was another instance's line, not a reused timestamp: logf
// always uses a fresh time.Now(), never a cached session time.
func logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	if logFile == nil {
		return
	}
	fmt.Fprintf(logFile, "[%d] %s  %s\r\n", os.Getpid(), time.Now().Format("2006-01-02 15:04:05.000"), fmt.Sprintf(format, args...))
	logFile.Sync()
}

func closeLog() {
	logf("MusashiGB exited normally")
	logMu.Lock()
	defer logMu.Unlock()
	if logFile != nil {
		logFile.Close()
		logFile = nil
	}
}

// logPanic records an unexpected Go panic with its stack trace before the app goes down.
func logPanic(where string) {
	if r := recover(); r != nil {
		logf("PANIC in %s: %v\r\n%s", where, r, debug.Stack())
		msgBox(app.hwnd, L("予期しないエラーが発生したため終了します。\n詳細は logs\\musashigb.log に記録されています。"), appName, MB_ICONERROR)
		os.Exit(2)
	}
}

// cleanupTempPlugins removes second-instance plugin copies left behind by a previous crash.
func cleanupTempPlugins() {
	files, _ := filepath.Glob(filepath.Join(os.TempDir(), "musashigb_p2_*.dll"))
	for _, f := range files {
		if os.Remove(f) == nil {
			logf("removed leftover temporary plugin %s", filepath.Base(f))
		}
	}
}

func romInfo(data []byte) string {
	if len(data) < 0x150 {
		return fmt.Sprintf("%d bytes", len(data))
	}
	title := ""
	for _, c := range data[0x134:0x143] {
		if c < 32 || c > 126 {
			break
		}
		title += string(rune(c))
	}
	return fmt.Sprintf("title=%q cgb=%02X type=%02X romsize=%02X ramsize=%02X size=%d", title, data[0x143], data[0x147], data[0x148], data[0x149], len(data))
}
