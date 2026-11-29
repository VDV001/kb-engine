package ozonads

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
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

func TestCampaignsHandlesFullLastPage(t *testing.T) {
	t.Parallel()
	for _, count := range []int{5000, 5001} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			t.Parallel()
			lastPage := 0
			c := Client{ClientID: "client", Secret: "secret", HTTP: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/client/token" {
					return response(200, `{"access_token":"access"}`), nil
				}
				page, err := strconv.Atoi(req.URL.Query().Get("page"))
				if err != nil || page != lastPage+1 || page > 51 {
					t.Fatalf("unexpected page after %d: %s", lastPage, req.URL)
				}
				lastPage = page
				first := (page-1)*100 + 1
				rows := make([]string, 0, 100)
				for id := first; id <= min(count, first+99); id++ {
					rows = append(rows, fmt.Sprintf(`{"id":"%d","advObjectType":"SKU","paymentType":"CPC"}`, id))
				}
				return response(200, `{"list":[`+strings.Join(rows, ",")+`]}`), nil
			})}}
			campaigns, err := c.Campaigns(t.Context())
			if count == 5000 && (err != nil || len(campaigns) != count) {
				t.Errorf("at limit: got %d campaigns, err = %v", len(campaigns), err)
			}
			if count > 5000 && (err == nil || campaigns != nil) {
				t.Errorf("over limit: got %d campaigns, err = %v", len(campaigns), err)
			}
			if lastPage != 51 {
				t.Errorf("checked %d pages, want 51 to confirm whether the last page was full", lastPage)
			}
		})
	}
}
