"""Interactive single-request checks for model access or LLMR token counting."""

import getpass
import http.client
import json
import sys
import warnings


MODEL = "claude-opus-5-5"


def count_body():
    # Match probeMessages in internal/gateway/messages_probe.go. No user content.
    return json.dumps({
        "model": MODEL,
        "messages": [{"role": "user", "content": "Call llmr_check with no arguments. When its result arrives, reply with just the word ready."}],
        "tools": [{
            "name": "llmr_check",
            "description": "Return ready without any external actions.",
            "input_schema": {"type": "object", "properties": {}, "additionalProperties": False},
        }],
    }, sort_keys=True, separators=(",", ":")).encode()


def count_error(status, response):
    # Never print arbitrary provider text, request IDs or account information.
    try:
        err = json.loads(response.read(32768)).get("error", {})
        message = str(err.get("message", "")).lower()
    except (ValueError, AttributeError):
        message = ""
    reasons = [
        (("credit balance", "insufficient credit", "out of credits"), "Insufficient API credits. Check Claude Console billing."),
        (("spend limit", "spending limit", "usage limit", "monthly limit"), "Check the workspace and organization spending limits."),
        (("billing", "payment"), "Check Claude Console billing and payment settings."),
        (("verification", "verify your organization"), "Check organization verification in Claude Console."),
        (("permission", "access to", "not authorized"), "Check the workspace's model permissions."),
        (("anthropic-version", "api version"), "Anthropic rejected the API version."),
        (("beta", "query parameter"), "Check the beta flag and query parameters."),
        (("input_schema", "tool", "additionalproperties"), "Anthropic rejected the tool definition."),
        (("model",), "Anthropic reported a model issue. Check model availability."),
    ]
    for terms, reason in reasons:
        if any(term in message for term in terms):
            return f"Token count HTTP {status}. {reason}"
    return f"Token count HTTP {status}. Cause undetermined. No generation attempted."


def check(key, count=False):
    if not (key.startswith("sk-ant-") and key.isascii() and key.isprintable()
            and " " not in key and len(key) <= 8192):
        return "Expected an Anthropic API key starting with sk-ant-. Nothing sent."
    conn = http.client.HTTPSConnection("api.anthropic.com", timeout=15)
    try:
        headers = {
            "anthropic-version": "2023-06-01",
            "x-api-key": key,
            "Accept": "application/json",
        }
        if count:
            headers["Content-Type"] = "application/json"
            conn.request("POST", "/v1/messages/count_tokens?beta=true", count_body(), headers=headers)
        else:
            conn.request("GET", "/v1/models?limit=1000", headers=headers)
        response = conn.getresponse()
        if response.status != 200:
            if count and response.status in (400, 404, 422):
                return count_error(response.status, response)
            return {
                401: "Anthropic rejected the credential. Check that your API key is active.",
                402: "Anthropic reported a billing issue. Check the Claude Console.",
                403: "Access denied. Check your workspace permissions.",
                429: "Rate limited. Try again after the limit resets.",
            }.get(response.status, f"HTTP {response.status}. Key status is inconclusive.")
        data = json.loads(response.read(4 * 1024 * 1024))
        if count:
            tokens = data.get("input_tokens") if isinstance(data, dict) else None
            if type(tokens) is int and tokens > 0 and not data.get("error"):
                return f"Token count passed ({tokens} input tokens). Generation was not tested."
            return "Unexpected token count response. No generation attempted."
        if not isinstance(data, dict) or not isinstance(data.get("data"), list):
            return "Unexpected response. Key status is inconclusive."
        found = any(isinstance(m, dict) and m.get("id") == MODEL
                    for m in data["data"])
        status = "listed" if found else "absent from this result"
        return f"Key accepted for model listing. Claude Opus 5.5 is {status}.\nGeneration and billing were not tested."
    finally:
        conn.close()


def main():
    if not sys.stdin.isatty():
        print("Open Check Claude Key.cmd in an interactive window.")
        return
    count = sys.argv[1:] == ["--count"]
    if count:
        print("Claude Opus 5.5 - token count only")
        print("Pressing Enter with a key sends one fixed LLMR test to api.anthropic.com.")
        print("No personal content is sent and no reply is generated.")
    else:
        print("This sends one model list request directly to api.anthropic.com.")
        print("No prompt is sent.")
    print("The key is hidden and is never saved by this tool.")
    print("Press Enter with an empty field to cancel.")
    try:
        with warnings.catch_warnings():
            warnings.simplefilter("error", getpass.GetPassWarning)
            key = getpass.getpass("Paste your Anthropic API key and press Enter (hidden) > ")
        print(check(key, count) if key else "Canceled.")
    except (KeyboardInterrupt, EOFError, getpass.GetPassWarning):
        print("Canceled.")
    except (OSError, ValueError, http.client.HTTPException):
        print("Could not read a valid response from Anthropic. Key status is inconclusive.")


if __name__ == "__main__":
    main()
