package gui

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

func TestUsageRequestsSearchProviderName(t *testing.T) {
	sandboxHome(t)
	now := holdUsageClock(t, time.Date(2026, 12, 7, 12, 0, 0, 0, time.Local))
	primary := provider.Provider{ID: "relay-one", Name: "星河 Edge", Key: "key", Chat: "http://127.0.0.1:1/v1", Models: []string{"atlas"}}
	for _, relay := range []provider.Provider{
		primary,
		{ID: "relay-two", Name: "星河 Edge Backup", Key: "key", Chat: "http://127.0.0.1:1/v1", Models: []string{"atlas"}},
	} {
		if err := provider.Save(relay); err != nil {
			t.Fatal(err)
		}
	}
	for index, record := range []usage.Record{
		{Provider: "relay-one", Host: "first.example", Model: "atlas", Session: "primary"},
		{Provider: "relay-two", Host: "second.example", Model: "atlas", Session: "backup"},
		{Provider: "relay", Host: "third.example", Model: "atlas", Served: "星河 Edge", Session: "served"},
		{Provider: "relay", Host: "fourth.example", Model: "atlas", Session: "unrelated"},
	} {
		record.Time = now.Add(-time.Duration(index+1) * time.Minute)
		record.Agent, record.Status, record.Input, record.Output = "codex", 200, 10, 1
		usage.Append(record)
	}
	mux := http.NewServeMux()
	usageRoutes(mux, folderOnly{})
	get := func(path string, query url.Values) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("GET", path+"?"+query.Encode(), nil))
		if response.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body)
		}
		return response
	}
	check := func(query url.Values, total int, sessions ...string) {
		t.Helper()
		response := get("/api/usage/requests", query)
		var page ledgerJSON
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, row := range page.Rows {
			got = append(got, row.Session)
		}
		if !slices.Equal(got, sessions) || page.Total != total || page.Calls != total {
			t.Fatalf("%v: sessions %v, total %d, calls %d, want %v and %d", query, got, page.Total, page.Calls, sessions, total)
		}
		var chartCalls int
		for _, bucket := range page.Series {
			chartCalls += bucket.Calls
		}
		if chartCalls != total {
			t.Fatalf("%v: chart calls %d, want %d", query, chartCalls, total)
		}
	}
	query := url.Values{"period": {"today"}, "q": {"  星河 eD  "}}
	check(query, 3, "primary", "backup", "served")
	query.Set("limit", "1")
	query.Set("offset", "1")
	check(query, 3, "backup")
	query.Del("limit")
	query.Del("offset")
	query.Set("provider", "relay-two")
	check(query, 1, "backup")
	query.Del("provider")
	rows, err := csv.NewReader(get("/api/usage/requests.csv", query).Body).ReadAll()
	if err != nil || len(rows) != 4 {
		t.Fatalf("search CSV: got %d lines, err %v", len(rows), err)
	}
	primary.Name = "北辰 Relay"
	if err := provider.Save(primary); err != nil {
		t.Fatal(err)
	}
	check(query, 2, "backup", "served")
	var heat usage.Heatmap
	if err := json.Unmarshal(get("/api/usage/heatmap", query).Body.Bytes(), &heat); err != nil || len(heat.Days) != 1 || heat.Days[0].Calls != 2 {
		t.Fatalf("search heatmap: %+v, err %v", heat.Days, err)
	}
	for _, needle := range []string{"北辰", "relay-one", "first.example"} {
		query.Set("q", needle)
		check(query, 1, "primary")
	}
	query.Set("q", " ")
	check(query, 4, "primary", "backup", "served", "unrelated")
}
