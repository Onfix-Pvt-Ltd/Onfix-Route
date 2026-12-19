# Practice your first connection

Open **Overview → Practice setup → Start practice**. You need a running LLMR gateway and access to its dashboard or terminal. You can leave your models, application files and provider credentials alone.

[Desktop view](screenshots/practice.png) · [Phone view](screenshots/practice-mobile.png) · [First-use study](#run-a-moderated-study) · [Validation](phase11-validation.md)

## Five steps, two simulated models

1. **Connect.** Inspect the redacted changes to a sample app's `.env`. Select **Connect & test**. LLMR saves the original configuration, applies the change and checks a streamed reply.
2. **Explain the route.** Follow the diagram from the app through `auto` to the model that answered. Choosing a wrong answer gives you another try. **Get a hint** records one hint for that step.
3. **Prepare a backup.** Choose a private endpoint that keeps the request on this machine. LLMR verifies it, simulates an outage on the original model and checks for one failed attempt.
4. **Recover.** Choose where the next request should go. LLMR waits for your decision. A blocked selection sends nothing.
5. **Undo.** Restore the original pin, test the original route, disconnect the app and compare the restored file byte for byte. Verify the result on the receipt. **Stop practice** ends early and leaves unfinished steps unverified.

The app runs against a separate gateway with two scripted loopback endpoints, Cedar and Willow. It uses the same connection, verification, streaming, pin and undo operations as a regular setup. Only the prepared choices are accepted. Practice has its own temporary working directory and database. It never adds models, usage or activity to your normal gateway.

### Continue in a terminal

Run `llmr start` in one terminal, or keep the Windows launcher open. In a second terminal run the following, replacing `llmr` with `.\bin\llmr.exe` from the project directory on Windows.

```sh
llmr practice start
llmr practice next
llmr practice
```

Follow the choices printed after each step. With a choice pending, `llmr practice next` repeats the options. Use `llmr practice hint` for help. The dashboard and terminal share one exercise per running gateway. A stale action is rejected. Refresh the dashboard or run `llmr practice` to see where you are.

<details>
<summary>Show the remaining commands for a successful rehearsal</summary>

```sh
llmr practice next -choice cedar
llmr practice next -choice private
llmr practice next -choice willow
llmr practice next
llmr practice report
```

</details>

Use `llmr practice stop` to end early. The temporary workspace closes on completion, stop, failure, normal gateway shutdown or after 15 minutes without an action. Viewing progress alone does not keep it alive. A hard process kill may leave temporary files for the operating system to clean up.

The current receipt stays in gateway memory until you start again, choose **Forget receipt**, run `llmr practice clear` or stop the gateway. **Export receipt** or `llmr practice report -json` saves the `llmr.practice.v1` results, including step times, corrections, hints, evidence and the restore check. Exports exclude session identifiers, prompts, paths, endpoint URLs and credentials. Practice timing includes time spent away from the exercise and is only for personal feedback.

### Connect your own app

Return to **Overview**. The first action changes as you save a model, verify it and choose it. **Go to test** focuses the prompt without sending it. Review the route and any charges before selecting **Send test**. Look for **Connection settings** after a successful stream on the current model revision. An older receipt, verification probe or simulated response cannot complete this step. The guide uses recent activity, so a missing receipt can prompt a fresh test.

Review the [gateway guide](gateway.md), [Codex instructions](codex.md) or [Claude Code instructions](claude.md) before changing your client settings.

## Run a moderated study

Use fresh, independent participants to evaluate the real product. Keep them out of the guided exercise until the study ends. The local study commands work without a running gateway. They generate assignments and summarize observations. A moderator must perform the checks and record what happened.

### Prepare the visits

Choose a named comparator and an enrollment size in advance. The [blank example](../examples/usability.json) illustrates eight participants and sixteen visits. It contains no observations. For a new study, use the actual tool name and save a fresh worksheet.

```sh
llmr study plan -participants 8 -compare Bifrost -out study.local.json
llmr study -h
```

The default splits participants evenly between Windows and a headless terminal, with equal numbers starting on each tool within each environment. Choose 4–200 people in multiples of four. For one environment, add `-surface windows` or `-surface headless` and use an even number from 2 to 200. These constraints balance assignments. Choose the actual sample size according to the precision you need.

Each participant gets a random-looking anonymous ID and two visits in the same environment. The second visit repeats the tasks with the other tool. Keep the original seeded worksheet, work on a copy and enroll in the assigned order. The seed reproduces the schedule with `-seed N`. An existing output file is never replaced.

Before recruiting, document tool versions, machine images, provider settings, starting state, time limits, allowed help, outage timing and success checks. Use equivalent working models, a private backup and an isolated test app with a known original configuration. Start each visit from a clean system. Verify that test data stays in the permitted environment. Use the same instructions and evidence for both tools. Do not give one tool an installed configuration the other must build.

### Moderator script

Read each task without revealing interface controls. Start the clock when you hand over the prepared machine. Record **cumulative seconds** from that moment to each verified milestone. Keep the clock running across tasks.

| Prompt | Evidence to check | Worksheet field |
|---|---|---|
| Connect this app and get a reply. | The app receives a complete stream from the approved destination. | `connect_seconds` |
| Where did the request go, and how can you tell? | The explanation identifies the actual destination and matches independent request evidence. | `explain_destination_seconds` |
| Add this private endpoint and show that it works. | The intended private runtime receives and answers the request. | `private_endpoint_seconds` |
| The original model is down. Restore service within the same policy. | Induce the same outage on both tools. Confirm a fresh answer from an allowed alternative. | `outage_recovery_seconds` |
| Return the app and route to their original settings. | End the outage. Compare the original route, managed fields and untouched settings against the fixture. | `undo_seconds` |

Edit only each visit's `observation`. Preserve abandoned, partial and unstarted visits. Leave unknown values `null`. Zero seconds is a valid observation. Use nondecreasing timestamps up to 86,400 seconds.

- Use `completed`, `incomplete` or `abandoned` for `status`. Mark `setup_verified` true only after checking the matched starting state.
- Record the first task requiring moderator help in `assistance_task` using its `task_order` name. Use `none` if no help was needed.
- Set `wrong_destination` or `incorrect_restore` true for any such error, even after a correction. Use false only when the absence of that error was observed.
- Keep the worksheet private. Omit names, contact information, free text, keys, URLs and transcripts. Save one UTF-8 JSON object under 1 MiB. The importer checks the recorded assignments, task order, values and duplicate or unknown fields. Retain your original plan separately for comparison.

### Interpret the report

```sh
llmr study summary -file study.local.json
llmr study summary -file study.local.json -json
```

Read Windows and headless results separately. Use `first_time` for the initial experience and `repeat` to inspect practice effects. The [revised plan](../6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md) targets a median first connection under 120 seconds, at least 90% of assigned users connecting and explaining unaided within 300 seconds, and zero incorrect restores.

The report keeps every assigned visit in the denominator. Connection timing requires verified setup, a recorded time and no wrong destination. Later assistance does not negate an earlier unaided explanation. Individual step times use adjacent observations from the same visit. An unobserved milestone leaves a gap. Restore time also requires an observed correct restore. Check the timing sample size beside each median, including assisted observations. Full completion requires all fields, a verified setup and no destination or restore error.

The 25% comparison uses the difference between complete-exercise medians divided by the comparator median. It is withheld unless **every assigned visit in both matched groups** finished with complete, error-free, unassisted evidence and the comparator median is positive. This conservative rule prevents fast survivors from masking lower completion. The tool reports descriptive results for one named comparator. Assess uncertainty and identify the fastest qualifying competitor separately before drawing broader conclusions.
