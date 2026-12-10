package api

import (
	"net/url"
	"testing"
)

func TestParseHotelSearchFilters(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		wantErr bool
	}{
		{name: "all filters", query: "name=Grand&city=Moscow&min_rating=3.5&max_rating=5&max_price=7000"},
		{name: "name and city are optional", query: "min_rating=1"},
		{name: "rating range is reversed", query: "min_rating=4.5&max_rating=4", wantErr: true},
		{name: "rating is outside range", query: "min_rating=0", wantErr: true},
		{name: "price is negative", query: "max_price=-1", wantErr: true},
		{name: "unknown filter", query: "check_in=2026-12-01", wantErr: true},
		{name: "duplicate filter", query: "city=Paris&city=London", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseHotelSearchFilters(mustParseQuery(t, tt.query))
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseHotelSearchFilters() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func mustParseQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	query, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatalf("parse query: %v", err)
	}
	return query
}
