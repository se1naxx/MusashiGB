package main

import (
	"bytes"
	"errors"
	"os"
)

// Loading a save state also puts the battery RAM back to the time of the
// state, and the .sav follows within seconds. So before anything is
// loaded, the save as it is now is copied to <rom>.sav.bak, for each
// player, and in link play both players are loaded or neither is.

// stateSide is one player's game for loadStates.
type stateSide struct {
	state  []byte                 // the state to load
	sav    string                 // path of the .sav
	snap   func() ([]byte, error) // the game as it is now
	load   func([]byte) bool      // false: refused, and the game is untouched
	loaded func()                 // called after each load that worked; may be nil
	sram   func() ([]byte, error) // the save in the game; nil: the cartridge has none
}

var (
	errStateSnap     = errors.New("the running game could not be kept")
	errStateBackup   = errors.New("the save could not be backed up")
	errStateRefused  = errors.New("the game does not take the state")
	errStateRollback = errors.New("a loaded game could not be put back")
)

// loadedSRAM is the save as the last loaded state left it, by .sav path.
// While the game still has it, there is nothing new to back up: loading
// the same state twice must not replace the backup of the first time.
// Main thread only.
var loadedSRAM = map[string][]byte{}

func (s stateSide) put(b []byte) bool {
	if !s.load(b) {
		return false
	}
	if s.loaded != nil {
		s.loaded()
	}
	return true
}

// loadStates loads all sides or none. The index says which side failed.
func loadStates(sides []stateSide) (int, error) {
	before := make([][]byte, len(sides))
	for i, s := range sides {
		var err error
		if before[i], err = s.snap(); err != nil {
			return i, errors.Join(errStateSnap, err)
		}
	}
	for i, s := range sides {
		now, err := s.sram()
		if err == nil && len(now) > 0 && !bytes.Equal(now, loadedSRAM[s.sav]) {
			err = writeFileAtomic(s.sav+".bak", now)
		}
		if err != nil {
			return i, errors.Join(errStateBackup, err)
		}
	}
	for i, s := range sides {
		if s.put(s.state) {
			continue
		}
		for k := range i {
			// Its own state of a moment ago; the core has no reason to
			// refuse it. If it does, nobody may be told all is as before.
			if !sides[k].put(before[k]) {
				return k, errStateRollback
			}
		}
		return i, errStateRefused
	}
	for _, s := range sides {
		if now, err := s.sram(); err == nil {
			loadedSRAM[s.sav] = now
		}
	}
	return 0, nil
}

// writeStates writes the states of a slot. The 2P half is ready on the
// disk before the 1P half replaces the old one. two nil: 1P plays alone,
// and a 2P half left by an earlier link play is no pair of this state; it
// is set aside so that nobody loads the two together. (The next link play
// save in this slot and a solo save after it replace the one set aside.)
// Two files cannot change at the same instant: if the PC stops between the
// last two renames, a new 1P half is left beside an old 2P half, with the
// new 2P half still there as .2p.new.
func writeStates(path string, one, two []byte) error {
	path2 := path + linkStateSuffix
	if two == nil {
		if err := writeFileAtomic(path, one); err != nil {
			return err
		}
		if err := os.Rename(path2, path2+".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.WriteFile(path2+".new", two, 0644); err != nil {
		return err
	}
	if err := writeFileAtomic(path, one); err != nil {
		os.Remove(path2 + ".new")
		return err
	}
	return os.Rename(path2+".new", path2)
}

const linkStateSuffix = ".2p"
