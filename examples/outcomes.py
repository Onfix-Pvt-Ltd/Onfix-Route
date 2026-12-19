"""Record an independently verified result on the local gateway.

Import report_outcome from an application, or add --send to submit one
outcome here. The preview performs no network request.
"""

import argparse
import http.client
import json
import os
import re


class OutcomeError(Exception):
    """Safe user-facing error with no task ID, credentials or response body."""


def _validate(decision_id, task_id, evaluator_version, result, port):
    if not isinstance(port, int) or not 1 <= port <= 65535:
        raise OutcomeError("Choose a loopback port between 1 and 65535.")
    if not decision_id or len(decision_id.encode("utf-8")) > 128 or decision_id.strip() != decision_id:
        raise OutcomeError("Supply the original decision receipt ID.")
    if (not 1 <= len(task_id) <= 256 or not task_id.isascii() or
            not task_id.isprintable() or task_id != task_id.strip()):
        raise OutcomeError("Use the original opaque task ID, 1 to 256 visible ASCII characters without edge spaces.")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}", evaluator_version):
        raise OutcomeError("Use an evaluator version of 1 to 64 letters, digits, dots, underscores or hyphens, starting with a letter or digit.")
    if result in ("helpful", "unhelpful"):
        return "LLMR_KEY", "rating"
    if result in ("correct", "incorrect"):
        return "LLMR_GRADER_KEY", "grader"
    raise OutcomeError("Choose helpful, unhelpful, correct or incorrect.")


def report_outcome(decision_id, task_id, evaluator_version, result, *, port=8787):
    """Submit one outcome and return the acknowledgement fields.

    Retain X-LLMR-Decision-ID and the original X-LLMR-Task value in the
    calling application after a successful stateless inference request.
    Use a scoped grader key only after an independent correctness check.
    Repeating the same result is safe. A conflicting result may be rejected.
    """
    key_env, source = _validate(decision_id, task_id, evaluator_version, result, port)
    key = os.environ.get(key_env, "")
    if not key or any(not "!" <= ch <= "~" for ch in key):
        raise OutcomeError(f"Set {key_env} privately in your environment.")
    body = json.dumps({
        "decision_id": decision_id,
        "task_id": task_id,
        "evaluator_version": evaluator_version,
        "result": result,
    }).encode("utf-8")
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=20)
    try:
        conn.request("POST", "/llmr/v1/outcomes", body, {
            "Authorization": "Bearer " + key,
            "Content-Type": "application/json",
        })
        response = conn.getresponse()
        if response.status != 200:
            messages = {
                400: "Check the required fields and evaluator version.",
                401: "The gateway rejected the key. Check current credentials.",
                403: "This key cannot submit the requested outcome.",
                404: "Completed task or endpoint unavailable. Check the original receipt and task ID.",
                409: "Outcome conflicts with existing evidence or current grader access.",
            }
            raise OutcomeError(messages.get(response.status, f"Gateway replied HTTP {response.status}."))
        ack = json.loads(response.read(65536))
    except (OSError, http.client.HTTPException):
        raise OutcomeError("Could not reach the local outcomes endpoint.") from None
    except (ValueError, UnicodeError):
        raise OutcomeError("Invalid response from the local outcomes endpoint.") from None
    finally:
        conn.close()
    if (not isinstance(ack, dict) or ack.get("source") != source or
            ack.get("status") not in ("recorded", "duplicate", "corrected") or
            type(ack.get("counted")) is not bool or type(ack.get("paused")) is not bool):
        raise OutcomeError("Unexpected outcome acknowledgement.")
    return {name: ack[name] for name in ("status", "source", "counted", "paused")}


class _ArgumentParser(argparse.ArgumentParser):
    def error(self, message):
        # Argument values could contain a misplaced secret. Keep errors generic.
        super().error("Check the required arguments with --help.")


def main():
    parser = _ArgumentParser(description=__doc__)
    parser.add_argument("--decision", required=True, help="receipt from X-LLMR-Decision-ID")
    parser.add_argument("--task", required=True, help="original opaque X-LLMR-Task value")
    parser.add_argument("--evaluator", required=True, help="evaluator version, e.g. app-v1")
    parser.add_argument("--result", required=True, choices=("helpful", "unhelpful", "correct", "incorrect"))
    parser.add_argument("--port", type=int, default=8787, help="LLMR loopback port")
    parser.add_argument("--send", action="store_true", help="submit one outcome")
    args = parser.parse_args()
    try:
        key_env, _ = _validate(args.decision, args.task, args.evaluator, args.result, args.port)
        if not args.send:
            print(f"Preview only. Use {key_env} and add --send to record an outcome.")
            return
        ack = report_outcome(args.decision, args.task, args.evaluator, args.result, port=args.port)
        print(json.dumps(ack))
    except OutcomeError as err:
        raise SystemExit(str(err)) from None


if __name__ == "__main__":
    main()
