package ozonads

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestCampaignsPaginatesAndKeepsExactIDs(t *testing.T) {
	t.Parallel()
	var pages []string
	c := Client{ClientID: "client", Secret: "secret", HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/client/token" {
			return response(200, `{"access_token":"access"}`), nil
		}
		query := req.URL.Query()
		if query.Get("advObjectType") != "SKU" || query.Get("pageSize") != "100" {
			t.Fatalf("missing campaign filter or page size: %s", req.URL)
		}
		page := query.Get("page")
		pages = append(pages, page)
		switch page {
		case "1":
			rows := make([]string, 100)
			for i := range rows {
				rows[i] = fmt.Sprintf(`{"id":"%d","advObjectType":"SKU","paymentType":"CPM"}`, i+1)
			}
			return response(200, `{"list":[`+strings.Join(rows, ",")+`]}`), nil
		case "2":
			// Ozon's OpenAPI example sends the id as an integer and list as an object.
			return response(200, `{"list":{"id":9007199254740993,"title":"Late CPC","advObjectType":"SKU","paymentType":"CPC"}}`), nil
		default:
			t.Fatalf("unexpected page: %s", page)
			return nil, nil
		}
	})}}
	list, err := c.Campaigns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pages, []string{"1", "2"}) {
		t.Fatalf("unexpected pages: %v", pages)
	}
	if len(list) != 1 || list[0].ID != "9007199254740993" || list[0].Title != "Late CPC" {
		t.Fatalf("unexpected campaigns: %+v", list)
	}
}
