package responses

import "encoding/json"

// FailureCode recognizes HTTP error envelopes, error events, and failed or
// incomplete Responses. Classify only known values, even for custom endpoints.
func FailureCode(data []byte) string {
	type issue struct {
		Code string `json:"code"`
	}
	var e struct {
		issue
		Error    issue `json:"error"`
		Response struct {
			Error      issue `json:"error"`
			Incomplete struct {
				Reason string `json:"reason"`
			} `json:"incomplete_details"`
		} `json:"response"`
	}
	if !uniqueJSON(data, true) || json.Unmarshal(data, &e) != nil {
		return ""
	}
	for _, code := range []string{e.Response.Error.Code, e.Error.Code, e.Code, e.Response.Incomplete.Reason} {
		switch code {
		case "subscription_sharing_usage_limit_exceeded", "subscription_sharing_usage_unavailable",
			"subscription_sharing_user_not_eligible", "subscription_sharing_unsupported_capability",
			"subscription_sharing_route_not_supported", "subscription_sharing_invalid_user",
			"subscription_sharing_user_unavailable", "chatpass_v2_scope_not_authorized",
			"chatpass_v2_invalid_authorization_context", "rate_limit_exceeded", "model_not_found",
			"unsupported_model", "context_length_exceeded", "max_output_tokens", "content_filter",
			"server_error", "invalid_request_error", "unsupported_parameter", "invalid_prompt",
			"insufficient_quota", "invalid_api_key", "token_expired":
			return code
		}
	}
	return ""
}
