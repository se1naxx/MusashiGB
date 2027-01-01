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
// Blank: the weekday text is UTF-8 on the server, but the game body
// is GB character codes (harness body "RIKORADI0001" + codes + 0x50).
// The UTF-8 -> GB code conversion is not done yet, so fetched text
// will not read correctly in game until that table exists. A body
// that already starts with RIKORADI is passed through unchanged.

// mobileFetch returns the news body bytes for "0001.txt".
type mobileFetch func() ([]byte, error)

type mobileAdapter struct {
	state string // probe / pkt / tail1 / tail2 / resp / rtail2
	pkt   []byte
	need  int
	cmd   byte
	out   []byte
	cfg   [192]byte
	req   []byte
	polls int
	fetch mobileFetch
	logf  func(string, ...any)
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
		if len(payload) >= 6 && payload[4] == 0 && payload[5] == 80 {
			return 0xa3, []byte{0}
		}
		return 0xa3, []byte{1}
	case 0x15: // send / receive poll
		return a.handleData(payload)
	case 0x11, 0x12, 0x17, 0x21: // dial / hang up / profile, seen in log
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

// httpBody serves only the two news paths the game asks for. The
// index is synthesized locally; the body comes from the fixed fetch.
func (a *mobileAdapter) httpBody(req string) []byte {
	switch {
	case strings.Contains(req, "news/index.txt"):
		return []byte("http://gameboy.datacenter.ne.jp/cgb/download?name=/01/CGB-BXTJ/news/0001.txt\r\n\r\n\r\n/0001.txt\r\n")
	case strings.Contains(req, "news/0001.txt"):
		if a.fetch == nil {
			return []byte("RIKORADI0001\x50")
		}
		body, err := a.fetch()
		if err != nil {
			if a.logf != nil {
				a.logf("mobile: news fetch failed: %v", err)
			}
			return []byte("RIKORADI0001\x50")
		}
		if bytes.HasPrefix(body, []byte("RIKORADI")) {
			return body
		}
		// UTF-8 -> GB character codes is still blank (see top).
		return append([]byte("RIKORADI0001"), append(body, 0x50)...)
	default:
		if a.logf != nil {
			a.logf("mobile: refused request %q", req)
		}
		return nil
	}
}

var mobileWeekday = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// mobileFetchNews is the only real network access: a fixed HTTPS GET
// of today's リコラジ text. The game cannot choose the host or path.
func mobileFetchNews(now time.Time) ([]byte, error) {
	url := "https://kuroiloliko.com/rikoraji/news/" + mobileWeekday[int(now.Weekday())] + ".txt"
	client := &http.Client{Timeout: 5 * time.Second}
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
