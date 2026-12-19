package chat

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecode(t *testing.T) {
	msg := "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\r\n\r\n"
	end := "data: [DONE]\n\n"
	for _, bad := range []string{msg, end, "data: {\"error\":{}}\n\n" + end, msg + msg + end, "data: {}\n\n", "data: not-json\n\n", "data: {\"choices\":[{},{}]}\n\n"} {
		if decode(strings.NewReader(bad), func(Event) error { return nil }) == nil {
			t.Error("accepted malformed stream")
		}
	}
	var events []Event
	if err := decode(strings.NewReader(": heartbeat\n\n"+msg+end), func(e Event) error { events = append(events, e); return nil }); err != nil || len(events) != 2 || events[0].Text != "ok" || !events[1].Done {
		t.Fatal(err, events)
	}
}
func TestRedirectAndScope(t *testing.T) {
	for _, bad := range []string{"http://provider.invalid", "https://secret@provider.invalid", "https://provider.invalid?key=test", "http://127.0.0.1/v1?", "http://127.0.0.1/v1#"} {
		if _, err := NewHTTP(bad, ""); err == nil {
			t.Error("accepted invalid endpoint")
		}
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/forbidden" {
			t.Error("followed redirect")
		}
		http.Redirect(w, r, "/forbidden", 307)
	}))
	defer s.Close()
	h, err := NewHTTP(s.URL, "dummy")
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	err = h.Stream(t.Context(), []byte("{}"), func(Event) error { return nil })
	if !errors.Is(err, HTTPError(307)) {
		t.Fatal(err)
	}
}
