package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestParseAvailabilityDate(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		want    string
		wantErr bool
	}{
		{name: "valid date", query: "date=2026-12-01", want: "2026-12-01"},
		{name: "missing date", wantErr: true},
		{name: "unknown parameter", query: "check_in=2026-12-01", wantErr: true},
		{name: "duplicate date", query: "date=2026-12-01&date=2026-12-02", wantErr: true},
		{name: "invalid date", query: "date=2026-02-30", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values, err := url.ParseQuery(tt.query)
			if err != nil {
				t.Fatal(err)
			}
			got, err := parseAvailabilityDate(values)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseAvailabilityDate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("parseAvailabilityDate() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPartialUpdatePayloadsLeaveUnspecifiedFieldsUnset(t *testing.T) {
	var user userUpdate
	if err := json.Unmarshal([]byte(`{"version":3,"name":"Updated"}`), &user); err != nil {
		t.Fatal(err)
	}
	if user.Version == nil || *user.Version != 3 || user.Name == nil || *user.Name != "Updated" {
		t.Fatalf("unexpected user update payload: %+v", user)
	}
	if user.Email != nil || user.Phone != nil {
		t.Fatalf("unspecified user fields should remain nil: %+v", user)
	}

	var hotel hotelUpdate
	if err := json.Unmarshal([]byte(`{"version":2,"city":"Paris"}`), &hotel); err != nil {
		t.Fatal(err)
	}
	if hotel.Version == nil || *hotel.Version != 2 || hotel.City == nil || *hotel.City != "Paris" {
		t.Fatalf("unexpected hotel update payload: %+v", hotel)
	}
	if hotel.Name != nil || hotel.Address != nil || hotel.Description != nil {
		t.Fatalf("unspecified hotel fields should remain nil: %+v", hotel)
	}
}

func TestExpectedVersion(t *testing.T) {
	tests := []struct {
		query   string
		want    int64
		wantErr bool
	}{
		{query: "version=4", want: 4},
		{query: "", wantErr: true},
		{query: "version=0", wantErr: true},
		{query: "version=1&version=2", wantErr: true},
		{query: "version=1&other=2", wantErr: true},
	}
	for _, tt := range tests {
		req := httptest.NewRequest("DELETE", "/hotels/1?"+tt.query, nil)
		got, err := expectedVersion(req)
		if (err != nil) != tt.wantErr {
			t.Errorf("expectedVersion(%q) error = %v, wantErr %v", tt.query, err, tt.wantErr)
		}
		if got != tt.want {
			t.Errorf("expectedVersion(%q) = %d, want %d", tt.query, got, tt.want)
		}
	}
}

func TestAdminOnlyRequiresConfiguredBearerToken(t *testing.T) {
	tests := []struct {
		name       string
		token      string
		header     string
		wantStatus int
	}{
		{name: "not configured", wantStatus: 503},
		{name: "missing token", token: "secret", wantStatus: 401},
		{name: "wrong token", token: "secret", header: "Bearer other", wantStatus: 401},
		{name: "valid token", token: "secret", header: "Bearer secret", wantStatus: 204},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{adminToken: tt.token}
			handler := s.adminOnly(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(204)
			})
			req := httptest.NewRequest("POST", "/hotels", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			recorder := httptest.NewRecorder()
			handler(recorder, req)
			if recorder.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
		})
	}
}
