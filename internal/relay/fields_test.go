package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestForwardFieldsPreservesRequestAndWire(t *testing.T) {
	var calls atomic.Int32
	var request string
	upstreamTarget := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		assertRequest(t, r, request)
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"index":0,"message":{"content":"done"},"finish_reason":"stop"}]}`)
	})
	// A nested model must not be rewritten when the top-level alias changes.
	request = `{"model":"auto","messages":[{"role":"user","content":"` + strings.Repeat("z", 1<<20) + `"}],"metadata":{"model":"auto","other":[true,null,"<tag>"]},"stream":false,"max_tokens":12}`
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(request), &fields); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(fields)
	r := ForwardFields(t.Context(), httptest.NewRecorder(), fields, upstreamTarget)
	after, _ := json.Marshal(fields)
	if !r.Completed || string(before) != string(after) || calls.Load() != 1 {
		t.Fatalf("lost request fidelity %+v", r)
	}
	for _, bad := range []map[string]json.RawMessage{nil, {"n": []byte("129")}, {"stream": []byte("1")}, {"metadata": []byte("{")}} {
		if result := ForwardFields(t.Context(), httptest.NewRecorder(), bad, upstreamTarget); result.Status != 400 {
			t.Fatal("accepted invalid fields")
		}
	}
	if calls.Load() != 1 {
		t.Fatal("dispatched invalid request")
	}
}
