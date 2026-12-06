package main

import "testing"

// テスト用の小さな DLL（testdata/netimport/、作り方は net_probe*.c と .def）。
// どれも ws2_32 の WSAStartup を import するだけで、読み込まれることはない（断られる）。
func TestDllNetworkImportTables(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{"testdata/netimport/net_byname.dll", "ws2_32.dll"},    // 名前で import
		{"testdata/netimport/net_byordinal.dll", "ws2_32.dll"}, // 番号だけで import（ImportedSymbols では見えなかった）
		{"testdata/netimport/net_delayload.dll", "ws2_32.dll"}, // 遅延読み込み（ImportedSymbols では見えなかった）
	} {
		got, err := dllNetworkImport(c.path)
		if err != nil || got != c.want {
			t.Errorf("%s: got (%q, %v), want %q", c.path, got, err, c.want)
		}
	}
}
