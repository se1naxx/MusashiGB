package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Mobile Adapter GB (リコラジ) test integration, 2027-01-01.
// The core needs no change: the host plays the adapter on the serial
// port through emu_link_enable / emu_run_slice / emu_link_set_in,
// the same API link play uses. The protocol state machine is the one
// proven in the investigation harness (mobile-textbox-2027-01-01):
// 0x99 0x66 packets, tail handshake, response packet.
//
// Fences (リコ, 2026-12-25): words only. No exchange, no item
// distribution, no events, no battle relay. Only the news commands
// seen in the harness log are answered; anything else gets an error
// reply and a log line. The game never reaches a real network: DNS
// and TCP are answered locally, and the only real fetch is a fixed
// HTTPS GET of the リコラジ weekday text (mobileFetchNews).
//
// The server converts the weekday text to GB character codes
// ("RIKORADI0001" + codes + 0x50). The host appends the metadata
// tail and generates the issue (reading screen) locally from the
// same codes; the screen layout was determined 2027-01-01 from an
// actual issue's screen-config section (リコ許可、資料コピー削除済み)
// and verified on a copy save: the reading screen opens, A/B exit,
// no 101-004.

// mobileFetch returns the news body bytes for "0001.txt".
type mobileFetch func() ([]byte, error)

// mobileCommonBody is the common text 「きょうは おやすみだよ。」
// in the server's converted form (same codes as an empty weekday
// on the server). An empty body breaks the game (他エラー点検
// 2027-01-01), so a failed fetch or a body that fails validation
// serves this instead of an empty description.
var mobileCommonBody = []byte("RIKORADI0001\xb7\xe2\xb3\xca\x7f\xb5\xd4\xbd\xd0\xe5\xc0\xd6\xe8\x50")

// mobileValidNewsBody reports whether b is a converted news body
// the game can read. The host does not trust the server conversion
// alone (レコ review 2027-01-01): the description must fit the
// 1行18文字・2行・改行込み37コード以内の basis, use only codes
// the server conversion can emit (plus newline 0x4F and the single
// terminating 0x50), and a dakuten 0xE5 must precede a base glyph
// it can actually voice. Anything else serves the common text, so
// a long or control-code body cannot overflow the 1-byte packet
// length or break the reading screen.
func mobileValidNewsBody(b []byte) bool {
	if !bytes.HasPrefix(b, []byte("RIKORADI0001")) {
		return false
	}
	desc := b[12:]
	// At least 2 codes (an empty or 1-code description breaks the
	// game), at most 37 codes, then the terminator.
	if len(desc) < 3 || len(desc) > 38 || desc[len(desc)-1] != 0x50 ||
		bytes.IndexByte(desc, 0x50) != len(desc)-1 {
		return false
	}
	codes := desc[:len(desc)-1]
	lines, glyphs := 1, 0
	for i := 0; i < len(codes); i++ {
		c := codes[i]
		switch {
		case c == 0x4f: // newline
			lines++
			if lines > 2 {
				return false
			}
			glyphs = 0
		case c == 0xe5: // dakuten: one glyph with its base
			if i+1 >= len(codes) || !mobileDakutenBase(codes[i+1]) {
				return false
			}
			i++
			glyphs++
		case mobileNewsCode(c):
			glyphs++
		default:
			return false
		}
		if glyphs > 18 {
			return false
		}
	}
	return true
}

// mobileNewsCode reports whether c is a single-glyph code the
// server conversion emits: katakana 0x80-0xAB, small katakana
// 0xAC-0xB0, hiragana 0xB1-0xDE, small hiragana and ー？
// 0xDF-0xE4, ！。ぁぅぇ 0xE7-0xEB, digits 0xF6-0xFF, and the
// symbols ：「」『』… space ・. Control codes, 0xE6 and the
// unused symbol slots are not convertible text.
func mobileNewsCode(c byte) bool {
	switch c {
	case 0x6d, 0x70, 0x71, 0x72, 0x73, 0x75, 0x7f, 0xe7, 0xe8, 0xe9, 0xea, 0xeb, 0xf2:
		return true
	}
	return (c >= 0x80 && c <= 0xe4) || c >= 0xf6
}

// mobileDakutenBase reports whether c can follow a dakuten 0xE5:
// the か・さ・た・は rows in both kana (katakana has no ヘ, so
// ベ is not convertible; hiragana へ is 0xCD, inside 0xCA-0xCE).
func mobileDakutenBase(c byte) bool {
	return (c >= 0x85 && c <= 0x93) || (c >= 0x99 && c <= 0x9c) ||
		(c >= 0xb6 && c <= 0xc4) || (c >= 0xca && c <= 0xce)
}

type mobileAdapter struct {
	state     string // probe / pkt / tail1 / tail2 / resp / rtail2
	pkt       []byte
	need      int
	cmd       byte
	out       []byte
	cfg       [192]byte
	req       []byte
	polls     int
	connected bool
	newsBody  []byte // fetched metadata body, for issue generation
	served    int    // news HTTP responses served this connection
	fetch     mobileFetch
	logf      func(string, ...any)
}

func newMobileAdapter(fetch mobileFetch, logf func(string, ...any)) *mobileAdapter {
	a := &mobileAdapter{state: "probe", fetch: fetch, logf: logf}
	a.cfg = mobileConfig192()
	return a
}

// mobileConfig192 is a synthetic adapter configuration: no real
// phone number, login or password (harness make_cfg, 2026-12-24).
func mobileConfig192() [192]byte {
	var cfg [192]byte
	copy(cfg[0:], "MA")
	copy(cfg[12:], "musashi-test")
	copy(cfg[44:], "musashi-pass")
	phone := "09000000000"
	nib := make([]int, 16)
	for i := range nib {
		nib[i] = 15
	}
	for i, c := range phone {
		nib[i] = int(c - '0')
	}
	for _, base := range []int{118, 142, 166} {
		for i := 0; i < 8; i++ {
			cfg[base+i] = byte(nib[2*i]<<4 | nib[2*i+1])
		}
		copy(cfg[base+8:], "127.0.0.1")
	}
	s := 0
	for _, b := range cfg[:190] {
		s += int(b)
	}
	cfg[190] = byte(s >> 8)
	cfg[191] = byte(s)
	return cfg
}

func mobilePacket(cmd byte, payload []byte) []byte {
	body := []byte{cmd, 0, 0, byte(len(payload))}
	body = append(body, payload...)
	ck := 0
	for _, b := range body {
		ck += int(b)
	}
	return append([]byte{0x99, 0x66}, append(body, byte(ck>>8), byte(ck))...)
}

// feed takes one byte the game sent and returns the byte the game
// receives on the next transfer (harness Adapter.feed).
func (a *mobileAdapter) feed(b byte) byte {
	switch a.state {
	case "probe":
		if b == 0x99 {
			a.state = "pkt"
			a.pkt = []byte{b}
		}
		return 0x4b
	case "pkt":
		a.pkt = append(a.pkt, b)
		if len(a.pkt) == 6 {
			a.need = 6 + int(a.pkt[5]) + 2
		}
		if a.need > 0 && len(a.pkt) >= a.need {
			a.cmd = a.pkt[2]
			a.state = "tail1"
		}
		return 0x4b
	case "tail1": // game sends 0x80; reply device+0x80 next
		a.state = "tail2"
		return 0x08 + 0x80
	case "tail2": // game sends ack; queue the response packet
		payload := []byte(nil)
		if a.need > 0 && len(a.pkt) >= 6 {
			payload = a.pkt[6 : 6+int(a.pkt[5])]
		}
		rc, resp := a.handle(a.cmd, payload)
		a.out = mobilePacket(rc, resp)
		a.pkt, a.need = nil, 0
		a.state = "resp"
		return a.cmd + 0x80
	case "resp":
		if b == 0x80 && len(a.out) == 0 {
			a.state = "rtail2"
			return 0x08 + 0x80
		}
		if len(a.out) > 0 {
			r := a.out[0]
			a.out = a.out[1:]
			return r
		}
		return 0x4b
	case "rtail2":
		a.state = "probe"
		return 0x00
	}
	return 0x4b
}

// resetSession forgets everything one dial session accumulated:
// the half-sent HTTP request, poll count, served count and the
// fetched body the issue is generated from.
func (a *mobileAdapter) resetSession(connected bool) {
	a.req, a.polls, a.served, a.newsBody = nil, 0, 0, nil
	a.connected = connected
}

// handle answers one command packet. Only the news flow observed in
// the harness log is served; see the fences at the top of the file.
func (a *mobileAdapter) handle(cmd byte, payload []byte) (byte, []byte) {
	switch cmd {
	case 0x10: // adapter present?
		return 0x90, []byte("NINTENDO")
	case 0x19: // read configuration, payload = offset, length
		if len(payload) < 2 {
			return 0x99, []byte{1}
		}
		off, ln := int(payload[0]), int(payload[1])
		if off > len(a.cfg) || off+ln > len(a.cfg) {
			return 0x99, []byte{1}
		}
		return 0x99, append([]byte{0}, a.cfg[off:off+ln]...)
	case 0x28: // DNS: answered locally, never a real lookup
		if a.logf != nil {
			a.logf("mobile: DNS query (%d bytes, answered locally)", len(payload))
		}
		return 0xa8, []byte{127, 0, 0, 1}
	case 0x23: // TCP connect: only the fake news endpoint, port 80
		// A new TCP connection starts a new HTTP request: drop any
		// half-sent request and poll count from the last one, so
		// stopping midway and reconnecting cannot resume stale
		// state (レコ review 2027-01-01). served/newsBody stay:
		// index, metadata and issue arrive over separate TCP
		// connections inside one dial session.
		a.req, a.polls = nil, 0
		if len(payload) >= 6 && payload[4] == 0 && payload[5] == 80 {
			return 0xa3, []byte{0}
		}
		return 0xa3, []byte{1}
	case 0x15: // send / receive poll
		return a.handleData(payload)
	case 0x12: // dial: a new session forgets the last one whole
		a.resetSession(true)
		return 0x92, []byte{0}
	case 0x13, 0x22: // hang up / logout: empty success (harness log)
		a.resetSession(false)
		return cmd + 0x80, nil
	case 0x17: // phone state: busy (4) while connected, else 0
		if a.connected {
			return 0x97, []byte{4}
		}
		return 0x97, []byte{0}
	case 0x11, 0x21: // seen in log
		return cmd + 0x80, []byte{0}
	default:
		if a.logf != nil {
			a.logf("mobile: unsupported command 0x%02x (%d bytes), refused", cmd, len(payload))
		}
		return cmd + 0x80, []byte{1}
	}
}

func (a *mobileAdapter) handleData(payload []byte) (byte, []byte) {
	if len(payload) > 1 { // send chunk
		if len(a.req)+len(payload)-1 > 4096 {
			a.req = nil
			return 0x95, []byte{1}
		}
		a.req = append(a.req, payload[1:]...)
		return 0x95, []byte{0}
	}
	// receive poll
	a.polls++
	if a.polls == 1 {
		body := a.httpBody(string(a.req))
		resp := fmt.Sprintf("HTTP/1.0 200 OK\r\nContent-Length: %d\r\n\r\n", len(body))
		return 0xa3, append([]byte{0}, append([]byte(resp), body...)...)
	}
	a.req, a.polls = nil, 0
	return 0x9f, []byte{0}
}

// httpBody serves only the news paths the game asks for. The index
// is synthesized locally (4 lines; upload/ranking lines empty so no
// personal data is sent), the metadata body comes from the fixed
// fetch plus the metadata tail, and the issue (reading screen) is
// generated locally from the same codes.
func (a *mobileAdapter) httpBody(req string) []byte {
	switch {
	case strings.Contains(req, "news/index.txt"):
		// Line 4 must be a full URL like line 1: a relative
		// "/issue.txt" cannot be parsed by the game and the
		// issue download stops with 20-000 (リコ Windows
		// 試し版 2027-01-01, reproduced on a copy save).
		return []byte("http://gameboy.datacenter.ne.jp/cgb/download?name=/01/CGB-BXTJ/news/0001.txt\r\n\r\n\r\nhttp://gameboy.datacenter.ne.jp/cgb/download?name=/01/CGB-BXTJ/news/issue.txt\r\n")
	case strings.Contains(req, "issue"):
		return mobileIssue(a.newsBody)
	case strings.Contains(req, "news/0001.txt"):
		a.served++
		if a.served >= 3 {
			// Third 0001 request is the issue download (index line 4
			// in older form); serve the generated issue.
			return mobileIssue(a.newsBody)
		}
		body := append([]byte{}, mobileCommonBody...)
		if a.fetch != nil {
			b, err := a.fetch()
			switch {
			case err != nil:
				if a.logf != nil {
					a.logf("mobile: news fetch failed, serving common text: %v", err)
				}
			case mobileValidNewsBody(b):
				body = b
			default:
				if a.logf != nil {
					a.logf("mobile: news body failed validation (%d bytes), serving common text", len(b))
				}
			}
		}
		a.newsBody = body
		// Metadata tail: ranking address B000, ranking length 0,
		// save-select end FF, ranking-select end 50. Without it the
		// game stops with 101-004 after "はい".
		return append(append([]byte{}, body...), 0x00, 0xb0, 0x00, 0x00, 0xff, 0x50)
	default:
		if a.logf != nil {
			a.logf("mobile: refused request %q", req)
		}
		return nil
	}
}

// mobileIssue builds the news issue (reading screen) from the
// metadata body codes. Layout (2027-01-01, copy-save verified):
// header 00 A0 + checksum dw + size dw (little endian, checksum =
// plain sum of body), then the screen config directly (the game
// loads the first screen at offset 6; an entry loadscreen script
// leaves the screen white). Screen: music, 0 custom palettes,
// 2 boxes, 2 strings (the two lines), menu config, 8 button
// script pointers relative to screen start, 1 menu item (やめる)
// with text/script/description pointers. A and B both exit.
func mobileIssue(meta []byte) []byte {
	desc := []byte{0x50}
	if len(meta) > 12 {
		desc = meta[12:]
	}
	desc = bytes.TrimSuffix(desc, []byte{0x50})
	if len(desc) == 0 {
		// No (or empty) metadata: an empty description breaks
		// the reading screen, so fall back to the common text.
		desc = mobileCommonBody[12 : len(mobileCommonBody)-1]
	}
	lines := bytes.SplitN(desc, []byte{0x4f}, 2)
	for len(lines) < 2 {
		lines = append(lines, nil)
	}
	aScript := []byte{0x03, 0x07, 0x30, 0xff} // playsound, exit, end
	bScript := []byte{0x03, 0x06, 0x30, 0xff}
	upScript := []byte{0x0e, 0xff}
	downScript := []byte{0x0f, 0xff}
	itemText := []byte{0xd4, 0xd2, 0xd9, 0x50} // やめる
	itemScript := []byte{0x30, 0xff}
	itemDesc := append(append([]byte{}, lines[0]...), 0x50)

	screen := []byte{0x32, 0x00} // music, custom palettes
	screen = append(screen, 2, 0, 3, 20, 10, 1, 3, 0, 12, 20, 6, 2, 4)
	screen = append(screen, 2)
	// String rows 5 and 7 (tilemap offsets 0x65/0x8d), one row
	// below the box top: a dakuten (0xE5) is drawn in the tile row
	// above its base glyph, so a first line on row 4 puts the
	// dakuten into the box border (リコ指摘 2027-01-01, the green
	// blob above で in あけましておめでとう).
	screen = append(screen, 0x65, 0x00)
	screen = append(screen, lines[0]...)
	screen = append(screen, 0x50, 0x8d, 0x00)
	screen = append(screen, lines[1]...)
	screen = append(screen, 0x50)
	screen = append(screen, 2, 9, 1, 1, 0, 2, 0x12, 0x04, 0x07, 0x04, 0x02, 0x04)
	ptrPos := len(screen)
	screen = append(screen, make([]byte, 16)...)
	screen = append(screen, 1, 0x19, 0x01, 0x12, 0x04, 0x00)
	itemPtrPos := len(screen)
	screen = append(screen, make([]byte, 6)...)
	off := len(screen)
	rel := map[string]int{}
	for _, kv := range []struct {
		name string
		data []byte
	}{{"a", aScript}, {"b", bScript}, {"up", upScript}, {"down", downScript},
		{"itext", itemText}, {"iscript", itemScript}, {"idesc", itemDesc}} {
		rel[kv.name] = off
		off += len(kv.data)
	}
	put := func(pos, q int) {
		screen[pos] = byte(q)
		screen[pos+1] = byte(q >> 8)
	}
	for i, q := range []int{rel["a"], rel["b"], 0xffff, 0xffff, 0xffff, 0xffff, rel["up"], rel["down"]} {
		put(ptrPos+2*i, q)
	}
	for i, q := range []int{rel["itext"], rel["iscript"], rel["idesc"]} {
		put(itemPtrPos+2*i, q)
	}
	body := append([]byte{}, screen...)
	for _, d := range [][]byte{aScript, bScript, upScript, downScript, itemText, itemScript, itemDesc} {
		body = append(body, d...)
	}
	ck := 0
	for _, b := range body {
		ck += int(b)
	}
	hdr := []byte{0, 0xa0, byte(ck), byte(ck >> 8), byte(len(body)), byte(len(body) >> 8)}
	return append(hdr, body...)
}

var mobileWeekday = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// mobileWeekdayJST picks the weekday in Japan time (UTC+9, no DST),
// not the PC's local timezone (Riko decision 2027-01-02). A fixed
// offset avoids depending on a timezone database being present.
func mobileWeekdayJST(now time.Time) string {
	return mobileWeekday[int(now.UTC().Add(9*time.Hour).Weekday())]
}

// mobileFetchNews is the only real network access: a fixed HTTPS GET
// of today's リコラジ text. The game cannot choose the host or path.
func mobileFetchNews(now time.Time) ([]byte, error) {
	url := "https://kuroiloliko.com/rikoraji/news/" + mobileWeekdayJST(now) + ".txt"
	return mobileFetchNewsURL(url)
}

func mobileFetchNewsURL(url string) ([]byte, error) {
	// Fixed URL only means fixed: a redirect to another host or
	// path is a failed fetch (common text), never followed
	// (レコ review 2027-01-01).
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MusashiGB (rikoraji news)")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4096))
}
