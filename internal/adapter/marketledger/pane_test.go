package marketledger

import (
	"net/http/httptest"
	"path/filepath"
	"testing"

	"golang.org/x/net/html"
)

func TestNativePaneContainsMovementsForm(t *testing.T) {
	handler := NewHandler(filepath.Join(t.TempDir(), "ledger.json"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	doc, err := html.Parse(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	var find func(*html.Node, string) *html.Node
	find = func(n *html.Node, needle string) *html.Node {
		for _, a := range n.Attr {
			if a.Key == "class" && a.Val == needle || a.Key == "id" && a.Val == needle {
				return n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if hit := find(c, needle); hit != nil {
				return hit
			}
		}
		return nil
	}
	panel := find(doc, "market-ledger")
	if panel == nil || find(panel, "ml-entry") == nil || find(panel, "ml-operation") == nil {
		t.Fatal("form and dialog must be mounted with the native pane")
	}
}
