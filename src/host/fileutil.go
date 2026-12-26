package main

import (
	"errors"
	"io/fs"
	"os"
)

// readSave reads a battery save. No file is a new game: nil, nil. A file
// that is there but cannot be read (locked by another program, no
// permission, a cloud file that is not here) is an error: starting the
// game without it would end with an empty save written over it.
func readSave(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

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

// What the player reads when a save is in danger: what happened, whether
// the save is safe, and what to do next.
const (
	saveTextUnreadable = "セーブのファイルを読めなかったので、ゲームを開くのをやめました。\n" +
		"このまま始めると、空のセーブで上書きしてしまうためです。\n\n" +
		"少し待つか、ほかのソフト（ウイルス対策、OneDrive など）を確かめてから、もう一度開いてください。\n\n"
	saveTextUnwritten = "ゲームのセーブを、ファイルに書けませんでした。\n" +
		"このまま閉じると、続きが消えます。\n\n" +
		"ゲームは開いたままにして、次を確かめてください。\n" +
		"・ディスクがいっぱいではないか\n" +
		"・ムサシを Program Files など、書けない場所に置いていないか\n" +
		"・ほかのソフトがファイルを使っていないか\n\n" +
		"直れば、ムサシが自動でもう一度書きます。\n\n"
	saveTextClose = "ゲームのセーブを、まだファイルに書けていません。\n" +
		"このまま閉じると、続きが消えます。\n\nそれでも閉じますか？"
)
