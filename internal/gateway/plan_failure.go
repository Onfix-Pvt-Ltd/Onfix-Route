package gateway

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/http"

	"llmr.local/internal/providermedia"
	"llmr.local/internal/responses"
)

// Only inspect failure envelopes the shared Responses parser will reject.
// Media preparation is idempotent and replays all bytes to that parser.
func preparePlanResponse(res *http.Response) (string, string) {
	if res.StatusCode == http.StatusOK && providermedia.Prepare(res, providermedia.SSE) {
		return "", ""
	}
	// A rejected prefix must never be re-probed from the middle of the body.
	if res.StatusCode == http.StatusOK {
		defer func() {
			res.Body.Close()
			res.Body = http.NoBody
		}()
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode >= 400 || media == "application/json" || media == "application/problem+json" || media == "" || media == "text/plain" || media == "application/octet-stream" {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 32<<10))
		if code := responses.FailureCode(raw); code != "" {
			return code, ""
		}
		if len(raw) == 0 && res.StatusCode == http.StatusOK {
			return "", "ChatGPT returned an empty reply. Your draft is still here."
		}
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
			media = "application/json"
		}
	}
	switch res.StatusCode {
	case http.StatusOK:
		if media == "application/json" {
			return "", "ChatGPT returned JSON instead of a reply stream. Your draft is still here."
		}
		return "", "ChatGPT returned an unexpected response format. Your draft is still here."
	case http.StatusUnauthorized:
		return "", "ChatGPT could not verify this connection (HTTP 401). Check account access under Providers."
	case http.StatusForbidden:
		return "", "ChatGPT denied this request (HTTP 403). Check your account, workspace permissions and region."
	case http.StatusTooManyRequests:
		return "", "ChatGPT is limiting requests (HTTP 429). Wait before trying again."
	case http.StatusServiceUnavailable:
		return "", "ChatGPT plan access is temporarily unavailable (HTTP 503). Keep this connection and try later."
	}
	return "", fmt.Sprintf("ChatGPT could not start a reply (HTTP %d). Your draft is still here.", res.StatusCode)
}

func planFailure(code, reason, httpDetail, fallback string) string {
	switch code {
	case "subscription_sharing_usage_limit_exceeded":
		return "ChatGPT reported a usage limit for this app or your plan."
	case "subscription_sharing_usage_unavailable":
		return "ChatGPT couldn’t check your allowance. Keep this connection and try later."
	case "subscription_sharing_user_not_eligible":
		return "ChatGPT plan access is unavailable for this account or workspace. Check eligibility with your workspace administrator."
	case "subscription_sharing_unsupported_capability", "unsupported_parameter":
		return "ChatGPT doesn’t support this request on your plan. Choose another model or start a new text chat."
	case "subscription_sharing_route_not_supported":
		return "ChatGPT doesn’t support this app’s request route. Changing your billing settings won’t help."
	case "subscription_sharing_invalid_user", "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return "ChatGPT could not authorize this app for your account. Check the account and plan permissions under Providers."
	case "subscription_sharing_user_unavailable", "server_error":
		return "ChatGPT is temporarily unavailable. Keep this connection and try later."
	case "model_not_found", "unsupported_model":
		return "This model is unavailable for ChatGPT plan access. Refresh models under Providers and choose another model."
	case "rate_limit_exceeded":
		return "ChatGPT is receiving too many requests. Wait before trying again."
	case "context_length_exceeded", "max_output_tokens":
		return "ChatGPT ran out of room for this reply. Shorten the question or start a new chat."
	case "content_filter", "invalid_prompt":
		return "ChatGPT could not answer this prompt. Try rephrasing it."
	case "token_expired", "invalid_api_key":
		return "ChatGPT rejected the session. Reconnect your account under Providers."
	case "invalid_request_error":
		return "ChatGPT rejected the request format. Your draft is still here."
	case "insufficient_quota":
		return "ChatGPT reported insufficient quota for this request. Check your plan settings."
	}
	if httpDetail != "" {
		return httpDetail
	}
	switch reason {
	case "upstream_response_failed":
		return "ChatGPT reported that the reply failed. Your draft is still here."
	case "upstream_response_incomplete":
		return "ChatGPT stopped before completing the reply. Try a shorter question."
	case "upstream_stream_interrupted":
		return "LLMR didn’t receive a complete ChatGPT reply stream. Your draft is still here."
	case "deadline_exceeded":
		return "ChatGPT didn’t finish in time. Your draft is still here."
	case "tool_call_blocked":
		return "ChatGPT requested a tool. This chat supports text only."
	case "invalid_request", "invalid_upstream_response":
		return "LLMR couldn’t read the ChatGPT response format. Your draft is still here."
	}
	return fallback
}
