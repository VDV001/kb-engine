package ozonhandoff

import "testing"

func TestPreviewLink(t *testing.T) {
	for url, want := range map[string]string{
		"dvk-ozon://preview/v1/123":                 "123",
		"dvk-ozon://preview/v1/900719925474099312":  "900719925474099312",
		"dvk-ozon://preview/v1/0":                   "",
		"dvk-ozon://preview/v1/0123":                "",
		"dvk-ozon://preview/v1/1234567890123456789": "",
		"dvk-ozon://preview/v1/１２３":                 "",
		"dvk-ozon://preview/v1/%31":                 "",
		"dvk-ozon://preview/v1/123?":                "",
		"dvk-ozon://preview/v1/123#":                "",
		"dvk-ozon://preview/v1/123/":                "",
		"dvk-ozon://preview/v1/123\n":               "",
		"dvk-ozon://preview:80/v1/123":              "",
		"dvk-ozon://preview@other.test/v1/123":      "",
		"dvk-ozon://preview/v2/123":                 "",
		"dvk-ozon://add/v1/123":                     "",
		"https://ozon.ru/product/123/":              "",
	} {
		if got := PreviewSKU(url); got != want {
			t.Errorf("PreviewSKU(%q) = %q, want %q", url, got, want)
		}
	}
}

func TestProtocolArguments(t *testing.T) {
	const link = "dvk-ozon://preview/v1/123"
	for _, tc := range []struct {
		name string
		args []string
		sku  string
		mode bool
	}{
		{"normal launch", nil, "", false},
		{"developer mode", []string{"-browser", "127.0.0.1:5555"}, "", false},
		{"unmarked link", []string{link}, "", false},
		{"valid protocol", []string{"--ozon-analog-preview", link}, "123", true},
		{"missing link", []string{"--ozon-analog-preview"}, "", true},
		{"invalid link", []string{"--ozon-analog-preview", "file:///fixture"}, "", true},
		{"extra flags", []string{"--ozon-analog-preview", link, "-browser", "127.0.0.1:5555"}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sku, mode := PreviewArgs(tc.args)
			if sku != tc.sku || mode != tc.mode {
				t.Errorf("PreviewArgs(%q) = %q, %v, want %q, %v", tc.args, sku, mode, tc.sku, tc.mode)
			}
		})
	}
}

func TestInboxKeepsLatestAcrossUIStartup(t *testing.T) {
	var inbox Inbox
	if got := inbox.Take(); got != "" {
		t.Fatalf("empty inbox = %q", got)
	}
	inbox.Offer("123")
	inbox.Offer("456")
	var notifications int
	inbox.Ready(func() { notifications++ })
	if got := inbox.Take(); got != "456" || notifications != 1 {
		t.Fatalf("cold launch = %q, %d notifications", got, notifications)
	}
	inbox.Offer("789")
	if got := inbox.Take(); got != "789" || notifications != 2 {
		t.Fatalf("running launch = %q, %d notifications", got, notifications)
	}
	if got := inbox.Take(); got != "" {
		t.Fatalf("preview replayed = %q", got)
	}
}
