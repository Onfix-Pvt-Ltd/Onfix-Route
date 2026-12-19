# Outcomes

Use **Outcomes** to see how users rated completed tasks, how many invoice answers an independent grader checked, and what still needs review. You can keep reviewing by hand in [Rollout](rollout.md), connect a grader, or use both. Every traffic increase requires a separate approval.

[Desktop](screenshots/outcomes.png) · [Mobile](screenshots/outcomes-mobile.png) · [Validation](phase8-validation.md) · [Python client](../examples/outcomes.py)

## Try it in a minute

Open [LLMR](../README.md) and choose **Outcomes → Explore example**. Select **Grader** in the source filter to inspect individual checks. The example has 35 correct grader checks, 10 correct operator reviews, six decisions waiting for review and nine sample slots still open. The 16 app ratings are separate. Exit the example to see your own data. No credentials or model calls are needed for the example.

To see a real field comparison using two fictional records, run this in the LLMR directory. No gateway is needed.

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr outcomes check -expected examples/invoice-expected.json -actual examples/invoice-actual.json
```

Both files have the required fields. The expected total is 1,190 cents and the answer says 119. The checker returns `incorrect` and sends nothing. With a gateway running, try `& $llmr outcomes demo`, `& $llmr outcomes status` or append `-json` for all retained records.

## Match the answer to its task

1. Choose an opaque `X-LLMR-Task` ID for the original inference call. Use 1–256 printable ASCII characters with no surrounding spaces. Use a new ID for each new task. Avoid personal information. Do not combine it with a session or thread header.
2. Save the task ID and the returned `X-LLMR-Decision-ID` together in your own application. For an invoice rollout, `X-LLMR-Review: challenger` identifies a reply selected for the challenger. It does not promise that the reply is in the first 60 completions.
3. Wait for the complete, successful answer. On a stream, read through its normal end. A preview, a token count, a rejected request or an interrupted stream cannot receive a grade. If a report arrives before the gateway has saved its receipt, retry the identical report after completion. Never repeat inference just to report feedback.
4. Use the result type that reflects the evidence you have.

| Who sends the outcome | Allowed results | What changes |
|---|---|---|
| App using `LLMR_KEY` | `helpful` or `unhelpful` | One rating on a retained Chat Completions, Responses or Messages task. Ratings have no routing effect. |
| Independent checker using `LLMR_GRADER_KEY` | `correct` or `incorrect` | A correct result counts once if the active challenger decision is in the sample. An incorrect result pauses the rollout, including on a retained decision outside the sample. |
| Signed-in operator | Correct or incorrect in **Rollout** | Shares the same correctness sample and pause rules. Manual review stays available without a grader. |

The gateway state directory defines the project boundary. Applications sharing the same gateway key share that boundary. Use separate directories and ports for separate trust domains.

## Connect an independent invoice grader

Start with a [qualified comparison](comparison.md) and an approved invoice pilot. From **Rollout**, choose **Connect a grader in Outcomes**. Name the evaluator version, for example `invoice-v1`, then choose **Create grader key**. Review the impact before confirming. Reveal the key once and store it in the grader's private environment as `LLMR_GRADER_KEY`. Keep it out of application frontends, source control, arguments and logs.

The key is restricted to correctness reporting for this activation. It cannot call models, read status, select a route or approve a stage. The first accepted grade fixes the evaluator version through the remaining stages. Rotating the key immediately replaces it. Revoking it prevents additional submissions without undoing accepted grades. A pause, stop or expiry blocks new grades. If you lose the key, rotate it.

The gateway verifies the key, version, task, decision and rollout. **The operator is responsible for the grader's independence and accuracy.** Use verified business records as the expected answers. Never use the model's own output as its answer key. If you cannot verify the answer, leave the review pending.

### Check two private files

Use separate JSON files with the exact four fields shown in [the expected answer](../examples/invoice-expected.json). Supply only the complete extracted answer in the actual file. Each file must be a regular file up to 64 KiB. The checker validates both records, rejects duplicate or missing fields, and compares invoice number, calendar date, currency and signed integer amount in minor units. Neither file nor its path is included in the outcome request. Malformed files and two paths to the same file stop the check.

```powershell
& $llmr outcomes check -expected truth.json -actual answer.json
```

After checking that the two files correspond to the exact decision, submit the result from the grader environment. Substitute your own matching IDs and approved version. An incorrect grade immediately pauses the pilot.

```powershell
& $llmr outcomes check -expected truth.json -actual answer.json -send -decision DECISION -task TASK -evaluator invoice-v1
```

For a separate automated checker, use `outcomes report` with its own independently determined result or import `report_outcome` from [examples/outcomes.py](../examples/outcomes.py). The Python command previews by default and requires `--send` to submit. These commands use loopback port 8787 by default. Use `-port` for the CLI or `--port` for Python to change it.

### Manage credentials from the terminal

Run the following as separate actions. Use `outcomes status -json` for the active `profile_version` and current `grant_id`. The issue command prints only the new secret to standard output. Capture it directly in a private environment. For rotation, add `-replace GRANT` with the current grant ID to the issue command.

```powershell
& $llmr outcomes status -json
$env:LLMR_GRADER_KEY = & $llmr outcomes issue -version PROFILE -evaluator invoice-v1
```

Revoke access with `& $llmr outcomes revoke -version PROFILE -grant GRANT`. Check status after an uncertain response before changing access again. Administrative commands read the selected gateway's control file. The report command needs only the matching environment credential and the local port.

## HTTP contract

Send `POST /llmr/v1/outcomes` as `application/json` to the gateway root, with one `Authorization: Bearer` credential. Use the app key for this rating example.

```json
{
  "decision_id": "dec_from_the_response",
  "task_id": "opaque-task-421",
  "evaluator_version": "app-v1",
  "result": "helpful"
}
```

For a trusted grade use the grader key, its exact approved version and a correctness result. Keep the request under 4 KiB. Extra, duplicate and misspelled fields are rejected. Evaluator versions accept 1–64 ASCII letters, digits, hyphens, underscores or dots, starting with a letter or digit. Use a public version label with no sensitive information.

A successful reply contains `status` (`recorded`, `duplicate` or `corrected`), `source`, `counted` and `paused`. The `counted` field indicates whether this result contributes to the sample. An exact retry reports `duplicate` and adds nothing. A conflicting rating is rejected. An incorrect grade can retract an earlier positive review from any stage in the same activation. Check **Rollout** after a pause. Changing a grade back cannot resume the rollout.

| HTTP status | Recovery |
|---|---|
| 400 or 415 | Check the four fields, version format and JSON content type. |
| 401 or 403 | Verify the credential, its scope and the gateway address. |
| 404 | Check the task and decision, completion state, retention and challenger eligibility. |
| 409 | Refresh the rollout, evaluator version and previous verdict. |
| 500 | Check gateway storage and refresh status before retrying. |

Authenticated admin clients can read `GET /admin/outcomes` or the read-only `?demo=1` view. Issue or rotate with `POST /admin/outcomes/issue` and JSON fields `profile_version`, `grant_id` and `evaluator_version`. Use an empty grant ID for first issue. Revoke via `POST /admin/outcomes/revoke` with the matching profile and grant IDs.

## Retention and privacy

- Activity holds up to 200 receipts, their ratings and any reviews outside the sample. Rotation or **Clear history** removes those entries. The Outcomes page shows current activation reviews and retained ratings. Its totals describe that window.
- The active rollout separately retains at most 60 sampled decisions per stage with keyed task digests and verdicts. Those survive restart and Activity cleanup. Stopping clears this sample and grader access. Any existing Activity receipts remain until cleared or rotated. Reviews from older installations without a task binding require manual review.
- LLMR stores a digest of the grader secret. The outcome submission stores decision IDs, public evaluator labels, result, source, stage and timing. Invoice content and raw task IDs are excluded. Your app remains responsible for keeping its private mapping and answer files secure.
