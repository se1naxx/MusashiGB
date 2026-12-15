//go:build windows

package main

import "fmt"

// SM83 disassembler for the GUI debugger (UI Phase 4).
//
// A pure decode of one instruction at addr: read is a byte reader
// (the core's DebugRead), and the result is the mnemonic plus the
// instruction length in bytes. Register/condition/ALU names follow
// the Programming Manual ch.4 instruction set (display only; the
// debugger never writes memory). Undocumented opcodes ($D3/$DB/$E3/$E4/
// $EB/$EC/$ED/$F4/$FC/$FD) decode as 1-byte "???" forms: the
// MusashiGB core locks the CPU on them (gb.c step() default:
// g.locked = 1), so disassembly always matches execution — stepping
// onto one never advances the PC (the debugger's step cap handles
// that). Those opcodes never appear in real ROMs or test ROMs.

var dbgR8 = [8]string{"B", "C", "D", "E", "H", "L", "(HL)", "A"}
var dbgR16 = [4]string{"BC", "DE", "HL", "SP"}
var dbgR16S = [4]string{"BC", "DE", "HL", "AF"}
var dbgR16M = [4]string{"BC", "DE", "HL+", "HL-"}
var dbgCond = [4]string{"NZ", "Z", "NC", "C"}
var dbgALU = [8]string{"ADD", "ADC", "SUB", "SBC", "AND", "XOR", "OR", "CP"}
var dbgROT = [8]string{"RLC", "RRC", "RL", "RR", "SLA", "SRA", "SWAP", "SRL"}
var dbgROT1 = [8]string{"RLCA", "RRCA", "RLA", "RRA", "DAA", "CPL", "SCF", "CCF"}

// dbgDisasm disassembles one instruction at addr. It returns the
// mnemonic text and the instruction length (1..3).
func dbgDisasm(read func(uint16) byte, addr uint16) (string, int) {
	peek16 := func(a uint16) uint16 {
		return uint16(read(a)) | uint16(read(a+1))<<8
	}
	op := read(addr)
	if op == 0xCB {
		cb := read(addr + 1)
		x := (cb >> 6) & 3
		y := (cb >> 3) & 7
		z := cb & 7
		switch x {
		case 0:
			return fmt.Sprintf("%s %s", dbgROT[y], dbgR8[z]), 2
		case 1:
			return fmt.Sprintf("BIT %d,%s", y, dbgR8[z]), 2
		case 2:
			return fmt.Sprintf("RES %d,%s", y, dbgR8[z]), 2
		default:
			return fmt.Sprintf("SET %d,%s", y, dbgR8[z]), 2
		}
	}
	x := (op >> 6) & 3
	y := (op >> 3) & 7
	z := op & 7
	q := (op >> 3) & 1
	p := (op >> 4) & 3
	if x == 0 {
		switch z {
		case 0:
			switch {
			case y == 0:
				return "NOP", 1
			case y == 1:
				return fmt.Sprintf("LD ($%04X),SP", peek16(addr+1)), 3
			case y == 2:
				return fmt.Sprintf("STOP $%02X", read(addr+1)), 2
			case y == 3:
				off := int32(int8(read(addr + 1)))
				return fmt.Sprintf("JR $%04X", uint16(int32(addr)+2+off)), 2
			default:
				off := int32(int8(read(addr + 1)))
				return fmt.Sprintf("JR %s,$%04X", dbgCond[y-4], uint16(int32(addr)+2+off)), 2
			}
		case 1:
			if q == 0 {
				return fmt.Sprintf("LD %s,$%04X", dbgR16[p], peek16(addr+1)), 3
			}
			return fmt.Sprintf("ADD HL,%s", dbgR16[p]), 1
		case 2:
			if q == 0 {
				return fmt.Sprintf("LD (%s),A", dbgR16M[p]), 1
			}
			return fmt.Sprintf("LD A,(%s)", dbgR16M[p]), 1
		case 3:
			if q != 0 {
				return fmt.Sprintf("DEC %s", dbgR16[p]), 1
			}
			return fmt.Sprintf("INC %s", dbgR16[p]), 1
		case 4:
			return fmt.Sprintf("INC %s", dbgR8[y]), 1
		case 5:
			return fmt.Sprintf("DEC %s", dbgR8[y]), 1
		case 6:
			return fmt.Sprintf("LD %s,$%02X", dbgR8[y], read(addr+1)), 2
		default:
			return dbgROT1[y], 1
		}
	}
	if x == 1 {
		if op == 0x76 {
			return "HALT", 1
		}
		return fmt.Sprintf("LD %s,%s", dbgR8[y], dbgR8[z]), 1
	}
	if x == 2 {
		return fmt.Sprintf("%s A,%s", dbgALU[y], dbgR8[z]), 1
	}
	// Block 3: explicit opcodes first. The valid JP/RET/CALL cc forms
	// are all listed here; what falls through to the z-switch below
	// for z==3/z==4 is only the illegal opcodes ($D3/$DB/$E3/$EB/
	// $E4/$EC/$F4/$FC), which the MusashiGB core executes as a 1-byte
	// CPU lock (gb.c step() default: g.locked = 1), so they decode as
	// 1-byte "???" forms. (gb-from-scratch's CPU instead NOPs them
	// and its disassembler shows CALL/RETI shapes here; this core
	// does not, so the disassembly matches THIS core's execution.)
	switch op {
	case 0xE0:
		return fmt.Sprintf("LDH ($FF%02X),A", read(addr+1)), 2
	case 0xF0:
		return fmt.Sprintf("LDH A,($FF%02X)", read(addr+1)), 2
	case 0xE8:
		return fmt.Sprintf("ADD SP,$%02X", read(addr+1)), 2
	case 0xF8:
		return fmt.Sprintf("LD HL,SP+$%02X", read(addr+1)), 2
	case 0xF3:
		return "DI", 1
	case 0xFB:
		return "EI", 1
	case 0xC3:
		return fmt.Sprintf("JP $%04X", peek16(addr+1)), 3
	case 0xC9:
		return "RET", 1
	case 0xD9:
		return "RETI", 1
	case 0xE9:
		return "JP HL", 1
	case 0xF9:
		return "LD SP,HL", 1
	case 0xE2:
		return "LDH (C),A", 1
	case 0xF2:
		return "LDH A,(C)", 1
	case 0xEA:
		return fmt.Sprintf("LD ($%04X),A", peek16(addr+1)), 3
	case 0xFA:
		return fmt.Sprintf("LD A,($%04X)", peek16(addr+1)), 3
	case 0xC0, 0xC8, 0xD0, 0xD8:
		return fmt.Sprintf("RET %s", dbgCond[(op>>3)&3]), 1
	case 0xC2, 0xCA, 0xD2, 0xDA:
		return fmt.Sprintf("JP %s,$%04X", dbgCond[(op>>3)&3], peek16(addr+1)), 3
	case 0xC4, 0xCC, 0xD4, 0xDC:
		return fmt.Sprintf("CALL %s,$%04X", dbgCond[(op>>3)&3], peek16(addr+1)), 3
	case 0xCD:
		return fmt.Sprintf("CALL $%04X", peek16(addr+1)), 3
	}
	switch z {
	case 0:
		return fmt.Sprintf("RET %s", dbgCond[y&3]), 1
	case 1:
		if q == 0 {
			return fmt.Sprintf("POP %s", dbgR16S[p]), 1
		}
		switch y {
		case 0:
			return "RET", 1
		case 1:
			return "RETI", 1
		case 2:
			return "JP HL", 1
		default:
			return "LD SP,HL", 1
		}
	case 2:
		return fmt.Sprintf("JP %s,$%04X", dbgCond[y&3], peek16(addr+1)), 3
	case 3:
		// Only illegal opcodes reach here ($D3/$DB/$E3/$EB): the
		// valid forms (JP, DI, EI, 0xCB) are handled above.
		return fmt.Sprintf("??? $%02X", op), 1
	case 4:
		// Only illegal opcodes reach here ($E4/$EC/$F4/$FC): the
		// valid CALL cc forms are handled above.
		return fmt.Sprintf("??? $%02X", op), 1
	case 5:
		if q == 0 {
			return fmt.Sprintf("PUSH %s", dbgR16S[p]), 1
		}
		if y == 0 {
			return fmt.Sprintf("CALL $%04X", peek16(addr+1)), 3
		}
		return fmt.Sprintf("??? $%02X", op), 1 // $DD/$ED/$FD: NOP in the CPU
	case 6:
		return fmt.Sprintf("%s A,$%02X", dbgALU[y], read(addr+1)), 2
	default:
		return fmt.Sprintf("RST $%02X", y*8), 1
	}
}
