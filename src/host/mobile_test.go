package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// exchange plays one command packet through the adapter the way the
// game does (harness Adapter.feed) and returns the response packet.
func exchange(t *testing.T, a *mobileAdapter, cmd byte, payload []byte) (byte, []byte) {
	t.Helper()
	for _, b := range mobilePacket(cmd, payload) {
		a.feed(b)
	}
	if r := a.feed(0x80); r != 0x88 {
		t.Fatalf("tail1 reply = 0x%02x, want 0x88", r)
	}
	if r := a.feed(0x88); r != cmd+0x80 {
		t.Fatalf("tail2 reply = 0x%02x, want 0x%02x", r, cmd+0x80)
	}
	var resp []byte
	for len(a.out) > 0 {
		resp = append(resp, a.feed(0x4b))
	}
	if r := a.feed(0x80); r != 0x88 {
		t.Fatalf("rtail reply = 0x%02x, want 0x88", r)
	}
	if r := a.feed(0x88); r != 0x00 {
		t.Fatalf("final reply = 0x%02x, want 0x00", r)
	}
	if len(resp) < 8 || resp[0] != 0x99 || resp[1] != 0x66 {
		t.Fatalf("bad response packet % x", resp)
	}
	ln := int(resp[5])
	if len(resp) != 6+ln+2 {
		t.Fatalf("response length %d, header says %d", len(resp), ln)
	}
	ck := 0
	for _, b := range resp[2 : 6+ln] {
		ck += int(b)
	}
	if resp[6+ln] != byte(ck>>8) || resp[7+ln] != byte(ck) {
		t.Fatalf("bad checksum in % x", resp)
	}
	return resp[2], resp[6 : 6+ln]
}

func TestMobileNewsFlow(t *testing.T) {
	fetched := false
	a := newMobileAdapter(func() ([]byte, error) {
		fetched = true
		return []byte("RIKORADI0001\x01\x02\x50"), nil
	}, nil)

	if rc, p := exchange(t, a, 0x10, nil); rc != 0x90 || string(p) != "NINTENDO" {
		t.Fatalf("0x10 = 0x%02x %q", rc, p)
	}
	// configuration read: offset 0, 16 bytes, status byte first
	if rc, p := exchange(t, a, 0x19, []byte{0, 16}); rc != 0x99 || p[0] != 0 || string(p[1:3]) != "MA" {
		t.Fatalf("0x19 = 0x%02x % x", rc, p)
	}
	if rc, p := exchange(t, a, 0x28, []byte("gameboy.datacenter.ne.jp")); rc != 0xa8 || !bytes.Equal(p, []byte{127, 0, 0, 1}) {
		t.Fatalf("DNS = 0x%02x %v", rc, p)
	}
	if rc, p := exchange(t, a, 0x23, []byte{127, 0, 0, 1, 0, 80}); rc != 0xa3 || p[0] != 0 {
		t.Fatalf("connect = 0x%02x %v", rc, p)
	}
	// GET index, then GET 0001 (the harness request shape)
	for _, path := range []string{"news/index.txt", "news/0001.txt"} {
		req := "GET /cgb/download?name=/01/CGB-BXTJ/" + path + " HTTP/1.0\r\nUser-Agent: CGB-BXTJ-00\r\n\r\n"
		if rc, p := exchange(t, a, 0x15, append([]byte{0}, req...)); rc != 0x95 || p[0] != 0 {
			t.Fatalf("send %s = 0x%02x %v", path, rc, p)
		}
		rc, p := exchange(t, a, 0x15, []byte{0})
		if rc != 0xa3 || p[0] != 0 || !strings.Contains(string(p), "HTTP/1.0 200 OK") {
			t.Fatalf("poll %s = 0x%02x %q", path, rc, p)
		}
		if path == "news/0001.txt" && !strings.Contains(string(p), "RIKORADI0001") {
			t.Fatalf("news body missing: %q", p)
		}
		// Index line 4 (issue download) must be a full URL:
		// a relative "/issue.txt" stops the game with 20-000.
		if path == "news/index.txt" && !strings.Contains(string(p),
			"\r\n\r\n\r\nhttp://gameboy.datacenter.ne.jp/cgb/download?name=/01/CGB-BXTJ/news/issue.txt\r\n") {
			t.Fatalf("index line 4 is not a full issue URL: %q", p)
		}
		if rc, p := exchange(t, a, 0x15, []byte{0}); rc != 0x9f || p[0] != 0 {
			t.Fatalf("close poll = 0x%02x %v", rc, p)
		}
	}
	if !fetched {
		t.Fatal("news fetch was not called")
	}
}

func TestMobileRefusals(t *testing.T) {
	a := newMobileAdapter(nil, nil)
	// unknown command: refused, not silently served
	if _, p := exchange(t, a, 0x42, []byte{1, 2}); len(p) != 1 || p[0] != 1 {
		t.Fatalf("unknown cmd reply = %v, want [1]", p)
	}
	// TCP to a non-80 port: refused
	if _, p := exchange(t, a, 0x23, []byte{127, 0, 0, 1, 0x1f, 0x90}); p[0] != 1 {
		t.Fatalf("connect :8080 reply = %v, want [1]", p)
	}
	// HTTP path outside news: empty body, no fetch
	req := "GET /cgb/download?name=/01/CGB-BXTJ/trade/index.txt HTTP/1.0\r\n\r\n"
	exchange(t, a, 0x15, append([]byte{0}, req...))
	_, p := exchange(t, a, 0x15, []byte{0})
	if strings.Contains(string(p), "RIKORADI") {
		t.Fatalf("non-news path served a body: %q", p)
	}
}

func TestMobileConfigChecksum(t *testing.T) {
	cfg := mobileConfig192()
	s := 0
	for _, b := range cfg[:190] {
		s += int(b)
	}
	if cfg[190] != byte(s>>8) || cfg[191] != byte(s) {
		t.Fatal("config192 checksum mismatch")
	}
}

func TestMobileIssueAndState(t *testing.T) {
	a := newMobileAdapter(func() ([]byte, error) {
		return []byte("RIKORADI0001\xb1\xb2\x4f\xb3\x50"), nil
	}, nil)
	// phone state: idle 0, busy 4 while connected
	if _, p := exchange(t, a, 0x17, nil); p[0] != 0 {
		t.Fatalf("0x17 idle = %v", p)
	}
	exchange(t, a, 0x12, nil)
	if _, p := exchange(t, a, 0x17, nil); p[0] != 4 {
		t.Fatalf("0x17 connected = %v, want [4]", p)
	}
	// metadata body carries the tail (101-004 guard)
	req := "GET /cgb/download?name=/01/CGB-BXTJ/news/0001.txt HTTP/1.0\r\n\r\n"
	exchange(t, a, 0x15, append([]byte{0}, req...))
	_, p := exchange(t, a, 0x15, []byte{0})
	if !bytes.HasSuffix(p, []byte{0x00, 0xb0, 0x00, 0x00, 0xff, 0x50}) {
		t.Fatalf("metadata tail missing: % x", p[len(p)-8:])
	}
	exchange(t, a, 0x15, []byte{0})
	// issue download: generated reading screen
	req = "GET /issue.txt HTTP/1.0\r\n\r\n"
	exchange(t, a, 0x15, append([]byte{0}, req...))
	_, p = exchange(t, a, 0x15, []byte{0})
	body := p[1:]
	i := bytes.Index(body, []byte("\r\n\r\n"))
	issue := body[i+4:]
	if len(issue) < 6 || issue[0] != 0 || issue[1] != 0xa0 {
		t.Fatalf("issue header = % x", issue[:6])
	}
	ck := int(issue[2]) | int(issue[3])<<8
	ln := int(issue[4]) | int(issue[5])<<8
	if ln != len(issue)-6 {
		t.Fatalf("issue size %d, body %d", ln, len(issue)-6)
	}
	sum := 0
	for _, b := range issue[6:] {
		sum += int(b)
	}
	if sum&0xffff != ck {
		t.Fatalf("issue checksum %04x, sum %04x", ck, sum&0xffff)
	}
	if !bytes.Contains(issue, []byte{0xb1, 0xb2, 0x50}) || !bytes.Contains(issue, []byte{0xd4, 0xd2, 0xd9, 0x50}) {
		t.Fatalf("issue strings missing: % x", issue)
	}
	// Lines sit on tile rows 5/7 so a dakuten (drawn one row above
	// its base glyph) stays inside the box, not in the border.
	if !bytes.Contains(issue, []byte{0x65, 0x00, 0xb1, 0xb2, 0x50, 0x8d, 0x00, 0xb3, 0x50}) {
		t.Fatalf("issue line offsets = % x, want rows 5/7 (0x65/0x8d)", issue)
	}
	exchange(t, a, 0x15, []byte{0})
	// logout / hang up: empty success
	if rc, p := exchange(t, a, 0x22, nil); rc != 0xa2 || len(p) != 0 {
		t.Fatalf("0x22 = 0x%02x %v", rc, p)
	}
	if rc, p := exchange(t, a, 0x13, nil); rc != 0x93 || len(p) != 0 {
		t.Fatalf("0x13 = 0x%02x %v", rc, p)
	}
}

// A failed fetch or a body that fails validation must serve the
// common text, never an empty description (empty breaks the game).
func TestMobileNewsFallbackCommon(t *testing.T) {
	req := "GET /cgb/download?name=/01/CGB-BXTJ/news/0001.txt HTTP/1.0\r\n\r\n"
	cases := map[string]mobileFetch{
		"fetch error": func() ([]byte, error) { return nil, errors.New("boom") },
		"no fetch":    nil,
		"raw utf8": func() ([]byte, error) {
			return []byte("あけましておめでとう。"), nil
		},
		"empty desc": func() ([]byte, error) {
			return []byte("RIKORADI0001\x50"), nil
		},
		"no terminator": func() ([]byte, error) {
			return []byte("RIKORADI0001\xb1\xb2"), nil
		},
	}
	for name, fetch := range cases {
		a := newMobileAdapter(fetch, nil)
		body := a.httpBody(req)
		if !bytes.HasPrefix(body, mobileCommonBody) {
			t.Fatalf("%s: body = % x, want common text", name, body)
		}
		if !bytes.HasSuffix(body, []byte{0x00, 0xb0, 0x00, 0x00, 0xff, 0x50}) {
			t.Fatalf("%s: metadata tail missing: % x", name, body)
		}
		issue := a.httpBody("GET /issue.txt HTTP/1.0\r\n\r\n")
		if !bytes.Contains(issue, mobileCommonBody[12:len(mobileCommonBody)-1]) {
			t.Fatalf("%s: issue lacks common text: % x", name, issue)
		}
	}
	// Issue generation alone (no metadata yet) also falls back.
	if issue := mobileIssue(nil); !bytes.Contains(issue, mobileCommonBody[12:len(mobileCommonBody)-1]) {
		t.Fatalf("mobileIssue(nil) lacks common text: % x", issue)
	}
}
