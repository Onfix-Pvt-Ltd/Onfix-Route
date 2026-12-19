# Windows desktop build

LLMR Desktop is a Windows x64 WPF application. The Team chat window, model picker, attachment dialog, approval flow and help use WPF. The optional interactive terminal and Workspace use the installed Microsoft WebView2 Runtime inside Desktop. Supported external links and account authorization can open the default browser.

Use the .NET 9 SDK, its Windows Desktop runtime, Go as specified in go.mod and the Microsoft WebView2 Runtime. From the repository root run the following in PowerShell.

    .\desktop\build.ps1 -Restore -Shortcuts

The first build needs NuGet and the Go module cache. The optional shortcuts are per-user. Keep the entire bin\desktop directory together. The app uses the bundled gateway on demand, shares a running LLMR instance when available and respects LLMR_HOME. Desktop does not change the user's default browser or start at login.

For a staged build and the Windows UI smoke test, run the following commands. Use a free loopback port 1234 and Node.js for the simulated runtime. The test operates an actual window with Windows UI Automation. It creates its own profile, checks the four-request discussion, opens the embedded workspace, closes the app and checks shutdown. It never needs provider keys.

    .\desktop\build.ps1 -Package .cache\desktop
    powershell.exe -NoProfile -File .\tests\desktop\smoke.ps1
    go test ./...

Pass `-Separate` to smoke.ps1 to exercise a separate profile. For compatibility testing, put a Phase 19 gateway at `.cache\desktop\llmr.exe` and run the script with `-Legacy`. The script starts that copy with a fresh profile and checks that exiting the desktop window leaves the shared service running.

## Phase 20 test profiles

Build the simulated CLI pair and run each mixed scenario separately. Run from the repository root after building the staged app. The scripts restrict CLI lookup to the fixture folder and redirect profile paths to disposable directories. Keep these binaries separate from installed executables.

    go build -o .cache\desktop\fixture\codex.exe ./tests/e2e/testdata/agents
    Copy-Item -LiteralPath .cache\desktop\fixture\codex.exe -Destination .cache\desktop\fixture\claude.exe
    powershell.exe -NoProfile -File .\tests\desktop\smoke.ps1 -Mixed -Flow Discussion
    powershell.exe -NoProfile -File .\tests\desktop\smoke.ps1 -Mixed -Flow Project
    powershell.exe -NoProfile -File .\tests\desktop\smoke.ps1 -Mixed -Flow Interactive

See [Phase 20 validation](../docs/phase20-validation.md), the [user guide](../docs/desktop.md) and the [illustrated PDF](../docs/LLMR-Desktop-Guide.pdf). The text guide is embedded in the executable. Regenerate the PDF with `node desktop/guide.cjs` from the root with playwright-core available and LLMR_CHROME pointing to Chrome. Package only the published application, its runtime dependencies, license files and the PDF. Exclude all WebView profiles, test binaries and temporary accounts.

## Phase 20.1 attachment tests

First build the staged app and simulated CLI pair above. Use the same NuGet cache as the staged build. The test executable hosts the Release desktop assembly with synthetic WPF paste events. It leaves the Windows clipboard alone.

    $env:NUGET_PACKAGES = Join-Path $PWD '.cache\nuget'
    dotnet publish tests/desktop/attachments/Attachments.csproj -o .cache/desktop/harness -c Release
    Copy-Item -LiteralPath '.cache\desktop\desktop\llmr.exe' -Destination '.cache\desktop\harness\llmr.exe' -Force
    foreach ($flow in 'Discussion', 'Project', 'Interactive') {
        powershell.exe -NoProfile -File .\tests\desktop\smoke.ps1 -Attachments -Flow $flow
        if ($LASTEXITCODE) { throw "Failed $flow" }
    }

See [Phase 20.1 validation](../docs/phase20.1-validation.md). Include the published PdfPig assemblies and PdfPig-LICENSE.txt when distributing Desktop. Keep the harness and simulated providers out of the package.

## Windows release

Use the same version in the Desktop project, application manifest, gateway version output and release notes. From the root, run the following command with an unused output directory.

    .\desktop\package.ps1 -Version 0.1.0 -OutputDirectory bin\release-0.1.0

The script checks the executable versions and verifies each ZIP entry against the staged files. It produces a Windows x64 ZIP, an illustrated PDF and SHA256SUMS.txt. The build is framework-dependent and unsigned. Publishing a stable version tag such as `v0.1.0` triggers the [release workflow](../.github/workflows/desktop-release.yml). The workflow builds from that tag, publishes the three assets and checks each download against the build output.
