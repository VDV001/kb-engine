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

const summaryPrefix = Scheme + "://attention/v1/"

var (
	skuPattern       = regexp.MustCompile(`^[1-9][0-9]{0,17}$`)
	summaryIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// Link is a local navigation target. A summary identifier grants no access by itself.
type Link struct {
	SKU       string `json:"sku,omitempty"`
	SummaryID string `json:"summaryId,omitempty"`
	Phone     bool   `json:"phone,omitempty"`
}

// SummaryURL builds the canonical native URL for a locally stored summary reference.
func SummaryURL(id string) string {
	if !summaryIDPattern.MatchString(id) {
		return ""
	}
	return summaryPrefix + id
}

// ParseLink recognizes only the versioned Ozon preview and summary routes.
func ParseLink(raw string) Link {
	if sku := PreviewSKU(raw); sku != "" {
		return Link{SKU: sku}
	}
	if id, ok := strings.CutPrefix(raw, summaryPrefix); ok && SummaryURL(id) == raw {
		return Link{SummaryID: id}
	}
	return Link{}
}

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
	link, protocol := ParseLaunchArgs(args)
	return link.SKU, protocol
}

// ParseLaunchArgs recognizes the fixed protocol invocation used by the Windows association.
func ParseLaunchArgs(args []string) (link Link, protocol bool) {
	if len(args) == 0 || args[0] != LaunchFlag {
		return Link{}, false
	}
	if len(args) != 2 {
		return Link{}, true
	}
	return ParseLink(args[1]), true
}

const phoneSummaryLimit = 16

// Inbox retains the latest native link and a bounded queue of confirmed phone
// summaries across WebView startup.
type Inbox struct {
	mu     sync.Mutex
	link   Link
	phone  []Link
	notify func()
}

func (i *Inbox) Offer(sku string) {
	i.OfferLink(Link{SKU: sku})
}

// OfferLink queues a validated Ozon link, including links received before startup.
func (i *Inbox) OfferLink(link Link) {
	if link == (Link{}) {
		return
	}
	i.mu.Lock()
	pending := i.pending()
	i.link = link
	notify := i.notify
	i.mu.Unlock()
	if !pending && notify != nil {
		notify()
	}
}

// OfferPhoneSummary preserves individually confirmed summaries until the WebView
// consumes them. A full queue refuses the command before a receipt is sent.
func (i *Inbox) OfferPhoneSummary(ref string) bool {
	if SummaryURL(ref) == "" {
		return false
	}
	i.mu.Lock()
	if len(i.phone) >= phoneSummaryLimit {
		i.mu.Unlock()
		return false
	}
	pending, notify := i.pending(), i.notify
	i.phone = append(i.phone, Link{SummaryID: ref, Phone: true})
	i.mu.Unlock()
	if !pending && notify != nil {
		notify()
	}
	return true
}

func (i *Inbox) pending() bool { return i.link != (Link{}) || len(i.phone) != 0 }

func (i *Inbox) Ready(notify func()) {
	i.mu.Lock()
	i.notify = notify
	pending := i.pending()
	i.mu.Unlock()
	if pending {
		notify()
	}
}

func (i *Inbox) Take() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	sku := i.link.SKU
	if sku != "" {
		i.link = Link{}
	}
	return sku
}

// TakeLink consumes the pending preview or summary link once.
func (i *Inbox) TakeLink() Link {
	i.mu.Lock()
	link := i.link
	i.link = Link{}
	if link == (Link{}) && len(i.phone) != 0 {
		link = i.phone[0]
		i.phone = i.phone[1:]
	}
	pending, notify := i.pending(), i.notify
	i.mu.Unlock()
	if pending && notify != nil {
		notify()
	}
	return link
}
