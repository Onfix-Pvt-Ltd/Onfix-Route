# Signed release packages

The Go release tool creates three ZIP archives with one matching LLMR executable in each, the README, guides, example clients and published evaluation records. The Windows archive includes launchers for the dashboard, Chat and Projects. The executable paths match the README so the same commands work from an extracted package.

| Platform | Archive | Executable |
|---|---|---|
| Windows x86-64 | `llmr-<version>-windows-amd64.zip` | `bin/llmr.exe` |
| Linux x86-64 | `llmr-<version>-linux-amd64.zip` | `bin/llmr-linux-amd64` |
| macOS Apple silicon | `llmr-<version>-macos-arm64.zip` | `bin/llmr-macos-arm64` |

The release directory has exactly five files, including `manifest.json` and `manifest.sig`. Manifest schema 1 records the release version and the three platform archives with their exact byte lengths and lowercase SHA-256 digests. The detached signature consists of 64 raw Ed25519 signature bytes over the complete manifest file. Preserve its exact JSON bytes, including the final newline.

ZIP entries use a fixed timestamp, fixed order and fixed Unix permissions. Repeated packaging with identical input bytes, signing key, version and Go toolchain gives byte-identical archives, manifest and signature. Reproducing the binaries themselves also requires the same source and build inputs.

## Local development signing

From the project root, build the three binaries. These PowerShell commands assume a Windows amd64 development machine with the Go toolchain available.

```powershell
New-Item -ItemType Directory -Force bin, .cache | Out-Null
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
go build -trimpath -o bin/llmr.exe ./cmd/llmr
$env:GOOS = 'linux'
go build -trimpath -o bin/llmr-linux-amd64 ./cmd/llmr
$env:GOOS = 'darwin'
$env:GOARCH = 'arm64'
go build -trimpath -o bin/llmr-macos-arm64 ./cmd/llmr
Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
```

Generate a development keypair outside the release directory, sign, then verify all packages. Use a fresh output directory. Key generation fails if either destination already exists. For repeated development runs you can reuse the local keypair and choose a new release output directory.

```powershell
go run ./cmd/llmr-release keygen -private-key .cache/llmr-release-dev-private.pem -public-key .cache/llmr-release-dev-public.pem
go run ./cmd/llmr-release package -source . -out bin/release-dev -version 0.0.0-dev -private-key .cache/llmr-release-dev-private.pem
go run ./cmd/llmr-release verify -dir bin/release-dev -public-key .cache/llmr-release-dev-public.pem
```

The PEM private key is an unencrypted PKCS#8 file created exclusively with Unix mode 0600 where supported. On Windows protect it using the ACLs on its containing directory. Keep private keys outside the release directory and the packaged source assets. The local `.cache` and `bin` directories are ignored by the project. Packaging uses an explicit file allowlist, and verification rejects missing, additional or unsafe entries. If packaging fails, discard the incomplete output directory and retry with a fresh one.

## Verify before extracting

Run the verifier from a trusted source checkout or a separately trusted build of the release tool. Independently obtain the publisher's Ed25519 public key in PEM SubjectPublicKeyInfo format from a trusted channel. The release directory must contain all five files, and the trusted public key must be stored separately.

```powershell
go run ./cmd/llmr-release verify -dir path/to/release -public-key path/to/trusted-publisher-public.pem
```

Verification checks the supplied key against the detached signature, validates the manifest schema and exact platform filenames, checks every archive's size and SHA-256 digest, and validates the archive entry names and file types. Any failure exits nonzero. Extract the matching verified archive to a fresh directory. Run `bin/llmr.exe start -open` from the Windows package (or double-click the launcher), `./bin/llmr-linux-amd64 start -open` on Linux or `./bin/llmr-macos-arm64 start -open` on macOS. Unix extractors should preserve the executable permission. If needed, run `chmod +x` on the binary before starting it.

## Publisher trust and platform coverage

Successful local verification proves that the development key signed the archived bytes. Public publisher trust requires a separately controlled release signing key, an authenticated distribution channel for the corresponding public key and a process for publishing key replacements. These steps are prerequisite to presenting a public download as publisher-authenticated. This tool supplies package-level signatures only. Windows Authenticode, Apple code signing and notarization require separate work with platform-specific credentials and validation.

Cross-compilation and signature checks cover package creation and integrity. Runtime support on each platform requires running the actual executable and platform-specific conformance checks. See [Phase 5 validation](phase5-validation.md) for measured coverage and outstanding checks.
