package ozonhandoff

import "testing"

func TestSummaryLink(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	const canonical = "dvk-ozon://attention/v1/" + id
	if got := SummaryURL(id); got != canonical {
		t.Fatalf("summary URL = %q, want %q", got, canonical)
	}
	if got := ParseLink(canonical); got != (Link{SummaryID: id}) {
		t.Fatalf("summary link target = %+v", got)
	}
	if got := ParseLink("dvk-ozon://preview/v1/123"); got != (Link{SKU: "123"}) {
		t.Fatalf("existing analog link target = %+v", got)
	}
	for _, raw := range []string{
		canonical + "?token=fixture",
		canonical + "#open",
		canonical + "/",
		"dvk-ozon://attention/v2/" + id,
		"dvk-ozon://attention:80/v1/" + id,
		"dvk-ozon://attention@elsewhere.invalid/v1/" + id,
		"dvk-ozon://attention/v1/%30" + id[1:],
		"dvk-ozon://attention/v1/123",
	} {
		if got := ParseLink(raw); got != (Link{}) {
			t.Errorf("invalid link %q parsed as %+v", raw, got)
		}
	}
	if got := SummaryURL("fixture?token=invalid"); got != "" {
		t.Fatalf("invalid id generated URL %q", got)
	}
}

func TestSummaryLaunchArgs(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	target, protocol := ParseLaunchArgs([]string{LaunchFlag, "dvk-ozon://attention/v1/" + id})
	if !protocol || target != (Link{SummaryID: id}) {
		t.Fatalf("summary launch = %+v, %t", target, protocol)
	}
	target, protocol = ParseLaunchArgs([]string{LaunchFlag, "dvk-ozon://attention/v1/" + id, "-browser"})
	if !protocol || target != (Link{}) {
		t.Fatalf("unexpected protocol arguments = %+v, %t", target, protocol)
	}
}

func TestSummaryInboxPreservesExistingPreviewAndConsumesSummaryOnce(t *testing.T) {
	var inbox Inbox
	const id = "0123456789abcdef0123456789abcdef"
	inbox.OfferLink(Link{SummaryID: id})
	if sku := inbox.Take(); sku != "" {
		t.Fatalf("summary exposed as preview SKU %q", sku)
	}
	notified := 0
	inbox.Ready(func() { notified++ })
	if got := inbox.TakeLink(); got != (Link{SummaryID: id}) || notified != 1 {
		t.Fatalf("pending summary = %+v, notifications = %d", got, notified)
	}
	if got := inbox.TakeLink(); got != (Link{}) {
		t.Fatalf("summary replayed = %+v", got)
	}
	inbox.Offer("123")
	if got := inbox.TakeLink(); got != (Link{SKU: "123"}) || notified != 2 {
		t.Fatalf("legacy preview = %+v, notifications = %d", got, notified)
	}
}

func TestPhoneSummaryInboxKeepsBothConfirmedSummaries(t *testing.T) {
	const first = "0123456789abcdef0123456789abcdef"
	const second = "ffffffffffffffffffffffffffffffff"
	var inbox Inbox
	if !inbox.OfferPhoneSummary(first) || !inbox.OfferPhoneSummary(second) {
		t.Fatal("did not accept both phone summaries")
	}
	notified := 0
	inbox.Ready(func() { notified++ })
	if got := inbox.TakeLink().SummaryID; got != first || notified != 2 {
		t.Fatalf("first=%q notifications=%d", got, notified)
	}
	if got := inbox.TakeLink().SummaryID; got != second || notified != 2 {
		t.Fatalf("second=%q notifications=%d", got, notified)
	}
}
