package imagegen

import (
	"encoding/base64"
	"testing"
)

func TestImageResolutionLimits(t *testing.T) {
	// 4096 x 4096 RGBA with one extra MiB for PNG overhead.
	encoded := int64(base64.StdEncoding.EncodedLen(4096*4096*4 + 1<<20))
	c := Client{URL: "https://ai-gateway.vercel.sh/v1", Model: "bytedance/seedream-4.5", Resolution: "4K"}
	if c.replyLimit() < encoded+1<<20 || MaxEncoded4K < encoded || c.replyLimit() > 100<<20 {
		t.Fatal("4K response or export limit")
	}
	c.MaxBytes = 128
	if c.replyLimit() != 128 {
		t.Fatal("explicit limit ignored")
	}
	c.MaxBytes = 0
	c.Resolution = "2K"
	if c.replyLimit() != defaultMax {
		t.Fatal("ordinary response limit changed")
	}
}
