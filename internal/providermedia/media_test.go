package providermedia

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type trackedBody struct {
	*strings.Reader
	read   int
	closed bool
}

func (b *trackedBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.read += n
	return n, err
}

func (b *trackedBody) Close() error {
	b.closed = true
	return nil
}

func TestPrepare(t *testing.T) {
	const stream = "\r\n: heartbeat\n\ndata: {}\n\n"
	const object = " \r\n{\"x\":1}\n"
	const withBOM = "\xef\xbb\xbf"
	for _, tc := range []struct {
		name    string
		headers []string
		body    string
		format  Format
		ok      bool
		read    bool
	}{
		{"declared", []string{"text/event-stream; charset=utf-8"}, stream, SSE, true, false},
		{"declared-json", []string{"application/json"}, withBOM + object, JSON, true, false},
		{"duplicate", []string{"text/event-stream", "TEXT/EVENT-STREAM; charset=utf-8"}, stream, SSE, true, false},
		{"joined-duplicate", []string{"text/event-stream, text/event-stream"}, stream, SSE, true, true},
		{"missing", nil, withBOM + stream, SSE, true, true},
		{"plain", []string{"text/plain; charset=utf-8"}, object, JSON, true, true},
		{"binary", []string{"application/octet-stream"}, withBOM + stream, SSE, true, true},
		{"malformed-parameter", []string{"text/event-stream; charset="}, stream, SSE, true, true},
		{"malformed-token", []string{"unknown"}, stream, SSE, true, true},
		{"conflicting", []string{"text/event-stream", "application/json"}, stream, SSE, false, false},
		{"joined-conflicting", []string{"text/event-stream, text/html"}, stream, SSE, false, false},
		{"explicit-json", []string{"application/json; charset="}, stream, SSE, false, false},
		{"explicit-html", []string{"text/html"}, stream, SSE, false, false},
		{"unsupported-payload", nil, "<html>private</html>", SSE, false, true},
		{"wrong-framing", nil, withBOM + object, SSE, false, true},
		{"wrong-framing-json", nil, stream, JSON, false, true},
		{"empty", []string{"text/plain"}, "", SSE, false, false},
		{"torn-preamble", nil, "eve", SSE, false, true},
		{"overlong-blank", nil, strings.Repeat("\n", maxProbe+1) + stream, SSE, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackedBody{Reader: strings.NewReader(tc.body)}
			res := &http.Response{Header: http.Header{"Content-Type": tc.headers}, Body: body}
			if got := Prepare(res, tc.format); got != tc.ok {
				t.Fatalf("prepare = %v, want %v", got, tc.ok)
			}
			if (body.read > 0) != tc.read || body.read > maxProbe {
				t.Fatalf("read %d bytes during prepare", body.read)
			}
			want := tc.body
			if tc.ok {
				// The plan transport and the Responses parser may prepare the
				// same response. Only one BOM should be removed.
				if !Prepare(res, tc.format) {
					t.Fatal("preparing an accepted response again failed")
				}
				want = strings.TrimPrefix(want, withBOM)
			}
			got, err := io.ReadAll(res.Body)
			if err != nil || string(got) != want {
				t.Fatal("probe did not replay the original payload", err)
			}
			if err := res.Body.Close(); err != nil || !body.closed {
				t.Fatal("body was not closed", err)
			}
		})
	}
}
