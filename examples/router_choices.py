"""Fill an LLMR worksheet with a simple, offline workload rule.

Replace choose() with your own router's single-choice adapter. It receives
only task identity, workload and deployment IDs. Keep the router/version
labels accurate. Never provide graders, results or answer keys to choose().
"""

import argparse
import json
import time
from pathlib import Path


def choose(task_id, family, models):
    """Example control. Route invoices to the first challenger."""
    return models[1] if family == "invoice" else models[0]


def unique(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("Repeated JSON field")
    return obj


def complete(raw):
    if len(raw) > 1 << 20:
        raise ValueError("Worksheet too large")
    sheet = json.loads(raw.decode("utf-8-sig"), object_pairs_hook=unique)
    if set(sheet) != {"schema", "matrix_id", "models", "router", "version", "mode", "decisions"}:
        raise ValueError("Unknown worksheet fields")
    if sheet["schema"] != "llmr.match.v1" or sheet["router"] or sheet["version"]:
        raise ValueError("Start with a blank worksheet")
    pool = tuple(sheet["models"])
    if not 2 <= len(pool) <= 4 or not 1 <= len(sheet["decisions"]) <= 1200:
        raise ValueError("Unexpected worksheet size")
    sheet.update(router="Invoice rule example", version="1.0", mode="default")
    for row in sheet["decisions"]:
        if set(row) != {"task", "family", "status", "model", "decision_ms", "decision_usd", "extra_calls"}:
            raise ValueError("Unexpected decision fields")
        if row["model"] or row["status"] or any(row[k] is not None for k in ("decision_ms", "decision_usd", "extra_calls")):
            raise ValueError("Decision already supplied")
        start = time.perf_counter_ns()
        model = choose(row["task"], row["family"], pool)
        elapsed = (time.perf_counter_ns() - start) / 1_000_000
        if model not in pool:
            raise ValueError("Unknown model")
        row.update(status="routed", model=model, decision_ms=elapsed, decision_usd=0, extra_calls=0)
    return sheet


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("worksheet", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    try:
        with args.worksheet.open("rb") as source:
            result = complete(source.read((1 << 20) + 1))
        data = json.dumps(result, ensure_ascii=False, indent=2)
        with args.output.open("x", encoding="utf-8") as output:
            output.write(data + "\n")
    except FileExistsError:
        parser.error("Choose a new output file. Existing files are preserved.")
    except (OSError, ValueError, TypeError, KeyError, RecursionError):
        parser.error("Check the blank UTF-8 worksheet and choose a writable output path.")
    print(f"Recorded {len(result['decisions'])} local choices. No model calls.")


if __name__ == "__main__":
    main()
