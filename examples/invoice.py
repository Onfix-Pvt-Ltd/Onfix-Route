"""Preview one invoice task on the local gateway. Add --send to send it once."""
import argparse
import http.client
import json
import os
import uuid
from pathlib import Path

PREFIX = (
    "Extract the supplier invoice. Return exactly one JSON object with keys "
    "invoice_number, invoice_date (YYYY-MM-DD), currency (ISO 4217), total_minor "
    "(final amount due in integer minor units). Do not use the purchase order number or subtotal.\n\n"
)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--file", type=Path, help="a UTF-8 text invoice, up to 2048 bytes")
    parser.add_argument("--port", type=int, default=8787, help="LLMR loopback port")
    parser.add_argument("--max-tokens", type=int, default=256, help="use the tested output limit")
    parser.add_argument("--task", default=str(uuid.uuid4()), help="a unique opaque task ID")
    parser.add_argument("--send", action="store_true", help="allow one matching profile request")
    args = parser.parse_args()
    key = os.environ.get("LLMR_KEY")
    if not key:
        parser.error("Set LLMR_KEY from llmr key first.")
    if not args.task.isascii() or not args.task.isprintable() or not args.task.strip():
        parser.error("Use a printable ASCII task ID.")
    document = (args.file.read_text(encoding="utf-8") if args.file else
                "Example Designs\nInvoice ED-125 · 2026-05-02\nAmount due USD 11.90")
    if not document.strip() or len(document.encode()) > 2048:
        parser.error("Use a nonempty invoice up to 2048 bytes.")
    headers = {
        "Authorization": "Bearer " + key,
        "Content-Type": "application/json",
        "X-LLMR-Workload": "invoice",
        "X-LLMR-Task": args.task,
    }
    body = json.dumps({
        "model": "auto",
        "stream": True,
        "stream_options": {"include_usage": True},
        "max_tokens": args.max_tokens,
        "messages": [{"role": "user", "content": PREFIX + document}],
    }).encode()
    conn = http.client.HTTPConnection("127.0.0.1", args.port, timeout=130)
    try:
        conn.request("POST", "/llmr/v1/plan", body, headers)
        response = conn.getresponse()
        plan = json.load(response)
        if response.status != 200:
            raise SystemExit(plan["error"]["message"])
        print("Task", args.task)
        print("Selected", plan["label"], "at", plan["destination"])
        print(plan["reason"])
        if plan.get("pilot_percent"):
            print("Approved invoice allocation", str(plan["pilot_percent"]) + "%")
        if plan.get("shadow"):
            print("Shadow forecast", plan["shadow"])
        if not args.send:
            print("Preview only. No inference sent.")
            return
        if not plan.get("experiment"):
            raise SystemExit("No matching invoice profile. Check Compare and the tested token limit.")
        headers["X-LLMR-Expected-Model"] = plan["id"]
        headers["X-LLMR-Profile-Version"] = plan["experiment"]
        headers["X-LLMR-Expected-Percent"] = str(plan.get("pilot_percent", 0))
        conn.request("POST", "/v1/chat/completions", body, headers)
        response = conn.getresponse()
        print("Decision", response.getheader("X-LLMR-Decision-ID"))
        if response.status != 200:
            raise SystemExit("Request blocked or failed. Check Activity before retrying.")
        review = response.getheader("X-LLMR-Review") == "challenger"
        for line in response:
            if not line.startswith(b"data:"):
                continue
            data = line[5:].strip()
            if data == b"[DONE]":
                print()
                if review:
                    print("Challenger reply. Use Outcomes to check the answer against an independent record.")
                return
            event = json.loads(data)
            if "error" in event:
                break
            for choice in event.get("choices", []):
                print(choice.get("delta", {}).get("content") or "", end="", flush=True)
        raise SystemExit("Incomplete stream. Inspect Activity before starting another task.")
    finally:
        conn.close()


if __name__ == "__main__":
    main()
