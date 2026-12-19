# Phase 8 validation · Outcomes

The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) leaves Phase 8 unnumbered. Its section 3 calls for authenticated, scoped, deduplicated outcomes and separate ratings and trusted evaluations. This phase applies those requirements to the existing [invoice rollout](rollout.md). It adds an optional way to complete individual checks. It does not authorize more traffic, enable online learning or change agent bindings.

[Outcomes guide](outcomes.md) · [Desktop example](screenshots/outcomes.png) · [Mobile example](screenshots/outcomes-mobile.png)

## Findings

| Exercise | Observed result |
|---|---|
| Complete invoice flow | Two local fixture providers returned 920 graded holdout results across 460 synthetic cases. Shadow, 1%, 5%, 25% and 100% worked through the real gateway. A streamed challenger answer returned its decision ID and review hint. An unhelpful rating left stage evidence unchanged. |
| Mixed reviews | The first stage accepted one grader verdict and 59 operator verdicts. The next two stages accepted 60 operator verdicts each. Every early increase failed. The harness aged the stage timestamps before approving each increase. An operator correction to the original grader verdict at 100% paused the rollout and reduced the first stage's count to 59. |
| Automated sample | In a separate isolated fixture, 60 grader reports satisfied the first sample. A later positive result outside the sample added zero reviews. After Activity cleanup and restart, outstanding sampled decisions remained reviewable. An early increase failed. A correction after the approved move to 5% retracted the original review and paused 5%. |
| Concurrent delivery | Sixteen simultaneous identical grade submissions recorded one new verdict. A manual and automatic positive review could not count the same decision twice. |
| Credential lifecycle | Inference and admin credentials could not submit grades. A grader could not call a model, inspect admin state or submit ratings. A replaced or revoked key lost access. Evaluator changes after a grade, stale approvals, missing qualification and expired profiles were rejected. |
| Task matching | Ratings worked on tagged Chat Completions, Responses and Messages. Unknown tasks, ambiguous sessions, count requests, incomplete tasks and stale decisions were rejected. A request with repeated JSON fields, trailing content or an oversized body failed. |
| Privacy | Synthetic private task IDs and the grader secret were absent from inspected API projections and the saved SQLite file. Outcome requests did not call providers. These checks cover the tested fixtures and persistence paths. |
| Local comparison | The built-in invoice checker detected a valid but incorrect total, accepted matching fields and refused duplicate fields or the same file as both inputs. Only explicit submission sent the verdict. The mock receiver checked that no invoice fields or file paths crossed the boundary. |
| Dashboard | Chrome exercised the read-only example, filtering, paging, keyboard cancellation, one-time reveal, rotation, trusted review, correction, pause, revocation and reload. Separate visual review covered 1440, 768 and 375 pixel widths. The final browser pass verified the jump from grader setup to request examples without a URL change. |
| Packaged app workflow | An isolated Windows process served a simulated chat. The CLI recorded one app rating. The Python client returned a duplicate for the identical report. Clearing Activity removed the rating. Demo browsing left the gateway state unchanged. |

## Verification

On Windows, `go test -count=1 -v ./...` passed **176 top-level tests** with the optional browser, SDK, installed Codex CLI and installed Claude Code suites enabled. Three symlink checks were skipped because the test account lacked permission to create symlinks. One was a top-level test and two were release subtests. Both `go vet ./...` and the separate `bench/bifrost` tests and vet passed. The final header and mobile navigation changes were checked again with the full invoice flow, the Outcomes browser test, rebuilt Windows CLI and vet.

The local development builds target Windows AMD64, Linux AMD64 and macOS ARM64. Only Windows was executed. The [release procedure](releases.md) uses a local development signing key. Keep production distribution and publisher credentials separate.

To repeat focused checks from a source checkout, run

```powershell
go test -count=1 ./internal/gateway ./internal/command -run 'Outcomes|InvoiceProfileFromHoldout|NativeMessagesGatewayLifecycle'
go test -count=1 ./...
go vet ./...
go -C bench/bifrost test -count=1 ./...
go -C bench/bifrost vet ./...
```

The optional browser tests require `LLMR_BROWSER_TESTS=1`, `LLMR_CHROME` and a resolvable `playwright-core` module. The extended client suites use `LLMR_SDK_TESTS=1`, `LLMR_CODEX_SMOKE=1` and `LLMR_CLAUDE_SMOKE=1` with their respective local installations.

## Limits

All evidence used synthetic fixtures and isolated state. No paid model trial, live workload promotion, user configuration change or comparative performance study was performed. The Bifrost tests establish only that the existing comparison code still passes. A trusted credential identifies an approved reporter. LLMR cannot establish that the supplied answer key is independent, that the caller chose the right two files or that an external grader is reliable. Model quality and savings still require representative, independently graded trials.
