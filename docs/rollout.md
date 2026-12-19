# Invoice rollout

Use **Rollout** to expand a qualified invoice route one step at a time. You decide whether to increase traffic. The gateway can pause a route automatically. It never increases the allocation automatically.

[Desktop view](screenshots/rollout.png) · [Mobile view](screenshots/rollout-mobile.png) · [Validation](phase7-validation.md) · [Qualify a pair](comparison.md)

## Explore without sending a prompt

[Start LLMR](../README.md), open **Rollout** and choose **Explore an example** when no rollout is active. Try **Collecting reviews**, **Waiting 24 hours**, **Ready for 25%**, **Full rollout** and **Paused**. These are read-only simulations. You can also run these commands with the gateway open, including while a real profile is active.

```powershell
$llmr = '.\bin\llmr.exe'
& $llmr rollout demo
& $llmr rollout demo -scenario collecting
& $llmr rollout status
```

The demo uses invented model names, receipts, prices and times. It contacts no model and writes no evidence. **Exit preview** returns to your gateway status.

## Start and review a real rollout

1. Use [Compare](comparison.md) to qualify a pinned reference and one challenger on a fresh, independent invoice holdout. Check both destinations, privacy settings, token prices, deadline and spending cap before approving any calls. A development comparison or Routing Lab replay cannot authorize traffic.
2. Choose **Enable shadow forecast** in Compare. The reference alone answers matching tasks. Review one matching application response or approve the optional synthetic shadow request. This request can incur provider charges. Review the result and explicitly approve **Start 1% pilot**.
3. Open **Rollout**. Check the models, stage, evidence expiry and next step. Match each pending decision ID with the `X-LLMR-Decision-ID` response header saved by your application. Check invoice number, issue date, currency and final amount in minor units against the original document. Mark the individual answer correct or incorrect. If you cannot verify it, leave it pending. When independent answer keys are available, use [Outcomes](outcomes.md) to authorize a grader for this activation. Operator and grader reviews share one sample.
4. When the stage is ready, inspect the proposed percentage and destination before approving the next increase. A new stage starts a fresh review sample. The original seven-day qualification expiry stays fixed. **Return to pin** remains available even when reviews are pending.

The challenger allocation applies only to new, explicitly tagged, stateless, single-user streaming invoice requests matching the [tested contract](comparison.md#connect-an-app). Untagged traffic, Codex, Claude Code, tool calls, conversation sessions and incompatible inputs stay on their existing paths. A stable hash of the activation version and task identity keeps smaller cohorts inside larger ones. Short batches may differ from the target percentage. A 100% rollout covers eligible traffic only, subject to current connection, capacity, policy and quota checks.

| Stage | What to expect |
|---|---|
| Shadow | Reference serves the request. Check the proposed challenger without duplicating inference. |
| 1% | Collect the first review sample with limited exposure. The next possible stage is 5%. |
| 5% | Review a fresh sample before considering 25%. |
| 25% | Review another fresh sample before considering 100%. |
| 100% | Continue monitoring spend, timing and individual reviews. There is no further increase. |

## What blocks an increase

The following operational defaults apply at 1%, 5% and 25%. They are additional checks after independent qualification. They do not establish a new statistical accuracy guarantee.

- The first **60** completed challenger tasks that pass the stream, timing, schema and usage checks form the required sample. Each must be independently reviewed correct. Later completions, shadow requests and reference traffic cannot replace or inflate that sample. Duplicate positive reviews are rejected.
- At least **24 hours** must have elapsed since the 60th completion. You can review answers during that interval. If the observation period would end at or beyond the original expiry, the stage cannot advance. No time-based reset or extension is available.
- Mean recorded challenger spend for the current stage must be below the holdout reference cost per success. The displayed reduction compares these two estimates. Correctness may still be unknown for unreviewed completions. This comparison does not include infrastructure costs or establish realized savings.
- All monitored requests must finish. Both verified deployments, credentials, the pin, destination policy, report and approval version must remain valid. Someone else's approval, a stop or a pause can make an open dialog stale. Refresh and inspect the latest status.

**Plan for the volume.** At 1%, expect roughly 6,000 qualifying tasks to collect 60 challenger completions. At 5% and 25%, the corresponding estimates are 1,200 and 240. Allow time for the three observation windows and feedback within seven days. Lower-volume workloads can remain pinned. Never manufacture traffic or select task IDs to fill a review sample.

## Stop or correct a decision

**Return to pin** ends the rollout for new work. Existing work finishes on its assigned deployment. The gateway does not retry completed tasks, replay requests in flight or move existing sessions. A negative review pauses the profile and quarantines the report, even when correcting a previously positive sampled verdict from an earlier stage of this activation. Review the incident, return to the pin and qualify on fresh independent data before trying again.

Failed or incomplete responses, missing or excessive usage, invalid invoice output and missed deadlines also halt monitored routing. After ten challenger completions, the cumulative mean and the most recent ten in a stage are each checked against the measured reference cost per success. Reaching that cost pauses the profile. If the gateway restarts with an unresolved monitored admission, it quarantines the associated report and never replays the request.

Activity keeps the last 200 receipts. The rollout journal separately keeps review IDs, timings, estimated costs, stage totals and up to 20 transitions. It contains no private prompt, document, model reply, provider credential or original task ID. **Clear history** clears Activity, its ratings and reviews outside the sample. Active grader access and sampled decisions are separate. The review queue survives receipt rotation, history clearing and restart. Stopping removes stage counters and the review sample, retaining the bounded transition history. Keep receipt-to-document mappings private in your own application.

## CLI and API

Use `rollout status -json` for machine-readable evidence. Copy the active version and a pending decision ID from your own status. The following are **individual operator actions**. A positive verdict requires an independent check. Use the advance command only after the gateway reports that exact next stage ready.

```powershell
& $llmr rollout status -json
& $llmr rollout feedback -id DECISION -correct=true
& $llmr rollout advance -version PROFILE -from 1 -to 5
```

For an incorrect result, submit `& $llmr rollout feedback -id DECISION -correct=false`. To stop, use `& $llmr rollout stop -version PROFILE`. Always refresh status after an uncertain response before making another decision.

| Authenticated admin request | Purpose |
|---|---|
| `GET /admin/rollout` | Show current traffic, gate, pending reviews, stage totals and history. |
| `GET /admin/rollout?demo=ready` | Get a simulation. Other values are `collecting`, `waiting`, `full` and `paused`. |
| `POST /admin/tests/feedback` | Review one decision with `{"id":"DECISION","correct":true}` or an explicit false verdict. |
| `POST /admin/rollout/advance` | Approve an adjacent stage with `{"version":"PROFILE","from":1,"to":5}`. |
| `POST /admin/rollout/stop` | End the named activation with `{"version":"PROFILE"}`. |

The [Python invoice example](../examples/invoice.py) checks the selected deployment, profile version and percentage from preview again on submission. Existing application clients can send `X-LLMR-Expected-Model`, `X-LLMR-Profile-Version` and `X-LLMR-Expected-Percent` to request the same checks. Use zero for the shadow percentage. Keep one stable opaque task ID per invoice. An inference key may submit personal ratings. It cannot read rollout status, approve changes or submit correctness reviews.
