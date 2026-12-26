package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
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

// keepSaveCopy writes b, a save that looks cut off, beside path under a new
// name with the time in it, and reads it back. It never writes over a file.
func keepSaveCopy(path string, b []byte, now time.Time) (string, error) {
	base := strings.TrimSuffix(path, filepath.Ext(path)) + ".short-" + now.Format("20060102-150405")
	for i := 1; i < 100; i++ {
		name := base + ".sav"
		if i > 1 {
			name = fmt.Sprintf("%s-%d.sav", base, i)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(b)
		if err == nil {
			err = f.Sync()
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			var back []byte
			if back, err = os.ReadFile(name); err == nil && !bytes.Equal(back, b) {
				err = errors.New("read back differs")
			}
		}
		if err != nil {
			os.Remove(name) // this call made it, and it is not a good copy
			return "", err
		}
		return name, nil
	}
	return "", fs.ErrExist
}

// saveIsShort reports whether b, read from a save file, is shorter than the
// cartridge's RAM. nil is no file (a new game), an empty file is short, and
// need 0 means the size is not known or there is no battery.
func saveIsShort(b []byte, need int) bool { return b != nil && len(b) < need }

// saveSizeText writes a size the way a player reads it; bytes is the word
// for a size that is not a whole number of KB.
func saveSizeText(n int, bytes string) string {
	if n >= 1024 && n%1024 == 0 {
		return fmt.Sprintf("%d KB", n/1024)
	}
	return fmt.Sprintf("%d %s", n, bytes)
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
	// %s: the size the game uses, the size of the file
	saveTextShort = "セーブのファイルが、いつもより短いです。途中で切れているかもしれません。\n\n" +
		"このゲーム：%s\nこのファイル：%s\n\n" +
		"このまま開くと、足りない所は空っぽになります。\n" +
		"開く時は、今のファイルを別の名前で残します。\n\n" +
		"このまま開きますか？\n（「いいえ」なら、何も変えずにやめます）\n\n"
	saveTextNoCopy = "今のセーブを別の名前で残せなかったので、ゲームを開くのをやめました。\n" +
		"元のファイルは、そのままです。\n\n" +
		"ディスクがいっぱいではないか、書ける場所にあるかを確かめてから、もう一度開いてください。\n\n"
	saveTextRefused = "セーブを読みこめませんでした。ゲームは、セーブがない状態で始まります。\n\n" +
		"元のファイルは、別の名前で残しました。\n"
	saveTextLinkStop = "2P のセーブを、まだファイルに書けていません。\n" +
		"このまま通信プレイを終わると、2P の続きが消えます。\n\n" +
		"それでも終わりますか？"
	stateTextNo2P = "このスロットには、2P の途中セーブがありません。\n" +
		"読み込むと、1P だけが昔に戻って、通信が合わなくなります。\n\n" +
		"それでも、1P だけ読み込みますか？"
	stateTextNoRollback = "2P の途中セーブを読み込めず、1P を元に戻すこともできませんでした。\n" +
		"1P だけが、途中セーブの時に戻っています。\n\n" +
		"このまま続けないで、ゲームを開き直してください。\n読み込む前のセーブは、ここにあります。\n\n"
	stateTextNoBackup = "今のセーブの控えを取れなかったので、途中セーブを読み込みませんでした。\n" +
		"ゲームは、何も変わっていません。\n\n" +
		"ディスクの空きと、フォルダに書けるかを確かめてください。\n\n"
	saveTextClose = "ゲームのセーブを、まだファイルに書けていません。\n" +
		"このまま閉じると、続きが消えます。\n\nそれでも閉じますか？"
)
