package events

import (
	"strings"
	"testing"
)

func TestDecodeNotificationAndFormat(t *testing.T) {
	event, err := DecodeNotification([]byte(`{
		"type":"booking.cancelled",
		"booking_id":42,
		"recipient_name":"Anna",
		"recipient_email":"anna@example.com",
		"check_in":"2026-12-01",
		"check_out":"2026-12-03",
		"payment_method":"cash_on_arrival",
		"items":[{"hotel_name":"Grand","room_type_name":"Standard","quantity":2,"total_price":10000}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	text := FormatNotification(event)
	for _, expected := range []string{"Anna", "№42", "отменено", "2026-12-01", "Grand", "Standard", "наличными"} {
		if !strings.Contains(text, expected) {
			t.Errorf("notification %q does not contain %q", text, expected)
		}
	}
}

func TestDecodeNotificationRejectsIncompleteEvent(t *testing.T) {
	if _, err := DecodeNotification([]byte(`{"type":"booking.created"}`)); err == nil {
		t.Fatal("expected invalid event to be rejected")
	}
}
