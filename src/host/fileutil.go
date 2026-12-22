package main

import "os"

// writeFileAtomic writes data to path via path+".tmp" then rename,
// so a crash mid-write leaves the old file whole (dedup trial
// 2026-12-21; was repeated in writeSRAM, writeSRAM2 and
// dumpSaveFile). On rename failure the temp file is KEPT, as the
// original per-site copies kept it: both callers are save writes,
// and a kept .tmp can be rescued by hand (2026-12-22, Claude).
// The Muppi backup writer (muppiWriteBackupFile) is deliberately
// stronger — CreateTemp, Sync, read-back verify, never overwrite —
// and stays separate.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err // .tmp stays for hand rescue; caller logs
	}
	return nil
}

// clampInt bounds v to [lo, hi]. Only for true clamps; config
// range checks reject out-of-range values instead and stay as
// they are (dedup trial 2026-12-21).
func clampInt(v, lo, hi int) int {
	return min(max(v, lo), hi)
}
