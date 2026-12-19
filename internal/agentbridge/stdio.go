package agentbridge

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"llmr.local/internal/collab"
	"llmr.local/internal/discussion"
	"llmr.local/internal/strictjson"
)

type object = map[string]any
type fields = map[string]json.RawMessage
type taskEnvelope struct {
	Brief  string
	Images []collab.Picture
}

type session struct {
	endpoint, secret   string
	client             *http.Client
	initialized, ready bool
}

// Serve exchanges newline-delimited JSON-RPC messages with the native CLI.
// A closeable input (including stdin) is closed on cancellation to wake reads.
func Serve(ctx context.Context, endpoint, secret string, in io.Reader, out io.Writer) error {
	host, portString, err := net.SplitHostPort(endpoint)
	port, portErr := strconv.Atoi(portString)
	key, keyErr := hex.DecodeString(strings.TrimPrefix(secret, "llmr_"))
	if err != nil || host != "127.0.0.1" || portErr != nil || port < 1 || port > 65535 ||
		endpoint != "127.0.0.1:"+strconv.Itoa(port) || keyErr != nil || len(key) != 32 || secret != "llmr_"+hex.EncodeToString(key) {
		return errors.New("invalid local turn configuration")
	}
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	s := session{endpoint: endpoint, secret: secret, client: &http.Client{
		Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if closer, ok := in.(io.Closer); ok {
		stop := context.AfterFunc(ctx, func() { closer.Close() })
		defer stop()
	}
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 128<<10)
	encoder := json.NewEncoder(out)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		response := s.dispatch(ctx, scanner.Bytes())
		if response != nil {
			if err := encoder.Encode(response); err != nil {
				return errors.New("could not write MCP response")
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if scanner.Err() != nil {
		return errors.New("could not read bounded MCP message")
	}
	return nil
}

func failure(id json.RawMessage, code int, message string) object {
	return object{"jsonrpc": "2.0", "id": id, "error": object{"code": code, "message": message}}
}

func success(id json.RawMessage, result any) object {
	return object{"jsonrpc": "2.0", "id": id, "result": result}
}

func stringField(data json.RawMessage) string {
	var s string
	json.Unmarshal(data, &s)
	return s
}

func fieldMap(data json.RawMessage) (fields, bool) {
	var f fields
	err := json.Unmarshal(data, &f)
	return f, err == nil && f != nil
}

func (s *session) dispatch(ctx context.Context, line []byte) object {
	if !json.Valid(line) {
		return failure(nil, -32700, "Invalid JSON")
	}
	var req fields
	if strictjson.Decode(line, &req) != nil || stringField(req["jsonrpc"]) != "2.0" || stringField(req["method"]) == "" {
		return failure(nil, -32600, "Invalid request")
	}
	method := stringField(req["method"])
	id := req["id"]
	if id == nil {
		if method == "notifications/initialized" && s.initialized {
			s.ready = true
		}
		return nil
	}
	if id[0] == '"' {
		sid := stringField(id)
		if len(sid) > 256 || (sid != "" && !safeText(sid)) || strings.Contains(sid, s.secret) {
			return failure(nil, -32600, "Invalid request ID")
		}
	} else if _, err := strconv.ParseInt(string(id), 10, 64); err != nil {
		return failure(nil, -32600, "Invalid request ID")
	}
	params, ok := fieldMap(req["params"])
	if req["params"] != nil && !ok {
		return failure(id, -32602, "Invalid parameters")
	}
	switch method {
	case "ping":
		return success(id, object{})
	case "initialize":
		client, valid := fieldMap(params["clientInfo"])
		_, caps := fieldMap(params["capabilities"])
		version := stringField(params["protocolVersion"])
		if s.initialized || !valid || !caps || stringField(client["name"]) == "" || stringField(client["version"]) == "" || version == "" {
			return failure(id, -32602, "Invalid initialization")
		}
		switch version {
		case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			version = "2025-11-25"
		}
		s.initialized = true
		return success(id, object{
			"protocolVersion": version,
			"capabilities":    object{"tools": object{}},
			"serverInfo":      object{"name": "llmr", "version": "1"},
		})
	}
	if !s.ready {
		return failure(id, -32002, "Initialize this session first")
	}
	switch method {
	case "tools/list":
		if _, hasCursor := params["cursor"]; hasCursor {
			return failure(id, -32602, "Invalid cursor")
		}
		return success(id, object{"tools": []object{
			{
				"name":        "get_task",
				"description": "Read the assigned task for this turn.",
				"inputSchema": object{"type": "object", "properties": object{}, "additionalProperties": false},
			},
			{
				"name":        "submit_result",
				"description": "Submit this turn's final handoff once after reading the task.",
				"inputSchema": object{
					"type":                 "object",
					"properties":           object{"summary": object{"type": "string", "minLength": 1, "maxLength": maxSummaryRunes}},
					"required":             []string{"summary"},
					"additionalProperties": false,
				},
			},
		}})
	case "tools/call":
		return s.call(ctx, id, params)
	default:
		return failure(id, -32601, "Method not found")
	}
}

func toolResult(id json.RawMessage, text string, isError bool) object {
	return success(id, object{"content": []object{{"type": "text", "text": text}}, "isError": isError})
}

func (s *session) call(ctx context.Context, id json.RawMessage, params fields) object {
	args, ok := fieldMap(params["arguments"])
	if !ok && params["arguments"] != nil {
		return failure(id, -32602, "Expected an arguments object")
	}
	var path, body string
	switch stringField(params["name"]) {
	case "get_task":
		if len(args) != 0 {
			return failure(id, -32602, "get_task takes an empty object")
		}
		path = "/task"
	case "submit_result":
		if len(args) != 1 || args["summary"] == nil {
			return failure(id, -32602, "Provide only the summary string")
		}
		path = "/result"
		body = stringField(args["summary"])
		if !safeSummary(body, s.secret) {
			return toolResult(id, "Provide a visible, redacted summary of at most 2000 characters.", true)
		}
	default:
		return failure(id, -32602, "Unknown tool")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+s.endpoint+path, strings.NewReader(body))
	if err != nil {
		return toolResult(id, "Local turn unavailable.", true)
	}
	req.Header.Set("Authorization", "Bearer "+s.secret)
	resp, err := s.client.Do(req)
	if err != nil {
		return toolResult(id, "Local turn unavailable.", true)
	}
	defer resp.Body.Close()
	if path == "/task" && resp.StatusCode == http.StatusOK {
		if resp.Header.Get("Content-Type") == "application/json" {
			var task taskEnvelope
			data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
			if err != nil || strictjson.Decode(data, &task) != nil || !discussion.SafeBrief(task.Brief) || !collab.SafeTransfer(task.Brief) || strings.Contains(task.Brief, s.secret) || collab.ValidatePictures(task.Images) != nil {
				return toolResult(id, "Unable to read the reviewed attachments.", true)
			}
			content := []object{{"type": "text", "text": task.Brief}}
			for _, picture := range task.Images {
				content = append(content, object{"type": "image", "data": picture.PNG, "mimeType": "image/png"})
			}
			return success(id, object{"content": content, "isError": false})
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxTextBytes+1))
		if err == nil && safeText(string(data)) && !strings.Contains(string(data), s.secret) {
			return toolResult(id, string(data), false)
		}
	}
	if path == "/result" && resp.StatusCode == http.StatusNoContent {
		return toolResult(id, "Handoff submitted.", false)
	}
	return toolResult(id, "Read the task first and submit once while this turn is active.", true)
}
