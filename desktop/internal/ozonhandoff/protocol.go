// Package ozonhandoff defines the native Ozon preview link and its in-memory delivery.
package ozonhandoff

import (
	"regexp"
	"strings"
	"sync"
)

const (
	Scheme = "dvk-ozon"
	// Windows passes the protocol payload after this fixed argument. A malformed
	// payload must never be interpreted as flags for another mode, such as -browser.
	LaunchFlag = "--ozon-analog-preview"
)

var skuPattern = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)

// PreviewSKU accepts exactly the canonical, versioned wire format.
func PreviewSKU(link string) string {
	sku, ok := strings.CutPrefix(link, Scheme+"://preview/v1/")
	if !ok || !skuPattern.MatchString(sku) {
		return ""
	}
	return sku
}

// PreviewArgs reports protocol mode even if the payload is invalid.
func PreviewArgs(args []string) (sku string, protocol bool) {
	if len(args) == 0 || args[0] != LaunchFlag {
		return "", false
	}
	if len(args) != 2 {
		return "", true
	}
	return PreviewSKU(args[1]), true
}

// Inbox retains one pending preview across WebView startup.
// ponytail: the newest request wins. A multi-item workflow would need a bounded
// queue and a UI for choosing among individually confirmed items.
type Inbox struct {
	mu     sync.Mutex
	sku    string
	notify func()
}

func (i *Inbox) Offer(sku string) {
	i.mu.Lock()
	pending := i.sku != ""
	i.sku = sku
	notify := i.notify
	i.mu.Unlock()
	if !pending && notify != nil {
		notify()
	}
}

func (i *Inbox) Ready(notify func()) {
	i.mu.Lock()
	i.notify = notify
	pending := i.sku != ""
	i.mu.Unlock()
	if pending {
		notify()
	}
}

func (i *Inbox) Take() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	sku := i.sku
	i.sku = ""
	return sku
}
