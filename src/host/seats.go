package main

// Four players on one Super Game Boy (リコ and ミューズ, 2026-12-26).
// The game asks for 2 or 4 players (MLT_REQ) and the core shows it as
// many as it asked for; the host only decides which seats it hands
// over. 1P and 2P keep the settings they always had.

const (
	seatsAuto = 0 // as many as the game asks for, up to 4
	seatsOff  = 1 // 1P only
	seats2    = 2 // up to 2P
)

var seatsChoices = [3]int{seatsAuto, seats2, seatsOff}

// seatMax is the last seat that can press a button.
func seatMax(mode int) int {
	switch mode {
	case seatsOff:
		return 1
	case seats2:
		return 2
	}
	return 4
}

// padSeat returns where the config keeps one player's controller.
func (c *Config) padSeat(player int) (id, name *string) {
	switch player {
	case 2:
		return &c.Pad2, &c.Pad2Name
	case 3:
		return &c.Pad3, &c.Pad3Name
	case 4:
		return &c.Pad4, &c.Pad4Name
	}
	return &c.Pad1, &c.Pad1Name
}

// seatOf tells which other player already uses a controller, 0 = none.
func (c *Config) seatOf(id string, except int) int {
	if id == "" {
		return 0
	}
	for p := 1; p <= 4; p++ {
		if used, _ := c.padSeat(p); p != except && *used == id {
			return p
		}
	}
	return 0
}

// seatFree: no player before this one uses the same controller (an old
// config may name one twice), so one press never counts for two.
func (c *Config) seatFree(player int) bool {
	id, _ := c.padSeat(player)
	q := c.seatOf(*id, player)
	return q == 0 || q > player
}

// seatKeys packs the four players for emu_set_input: bits 0-7 = 1P,
// 8-15 = 2P, 16-23 = 3P, 24-31 = 4P.
func seatKeys(p1 uint32, others [3]uint32, mode int) uint32 {
	k := p1 & 0xFF
	for i, o := range others {
		if i+2 <= seatMax(mode) {
			k |= (o & 0xFF) << (8 * (i + 1))
		}
	}
	return k
}
