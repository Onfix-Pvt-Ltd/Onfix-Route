package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	manifestName    = "manifest.json"
	signatureName   = "manifest.sig"
	schemaVersion   = 1
	maxManifestSize = 65536
)

type platform struct {
	Name   string
	Binary string
}

var platforms = []platform{
	{Name: "windows-amd64", Binary: "bin/llmr.exe"},
	{Name: "linux-amd64", Binary: "bin/llmr-linux-amd64"},
	{Name: "macos-arm64", Binary: "bin/llmr-macos-arm64"},
}

// The only project files eligible for packaging are these published assets
// and the selected platform's binary and launcher.
var commonAssets = []string{
	"README.md",
	"6f30164b-6317-4a0c-a3b4-616e91fecb6d_plan.md",
	"bench/results/README.md",
	"bench/results/windows-128k.json",
	"bench/results/windows-1m.json",
	"bench/results/windows-4k-r2.json",
	"bench/results/windows-4k-r3.json",
	"bench/results/windows-4k.json",
	"bench/results/windows-burst.json",
	"bench/results/windows-whole-tasks.json",
	"bench/results/windows-gateway-latency.json",
	"docs/claude.md",
	"docs/codex.md",
	"docs/comparison.md",
	"docs/conformance.md",
	"docs/gateway.md",
	"docs/lab.md",
	"docs/match.md",
	"docs/outcomes.md",
	"docs/phase4-validation.md",
	"docs/phase5-validation.md",
	"docs/phase6-validation.md",
	"docs/phase7-validation.md",
	"docs/phase8-validation.md",
	"docs/phase9-validation.md",
	"docs/phase10-validation.md",
	"docs/phase11-validation.md",
	"docs/phase12-validation.md",
	"docs/workspace.md",
	"docs/phase13.2-validation.md",
	"docs/projects.md",
	"docs/phase14-validation.md",
	"docs/editor.md",
	"docs/phase15-validation.md",
	"docs/teams.md",
	"docs/phase16-validation.md",
	"docs/pairing.md",
	"docs/phase16.1-validation.md",
	"docs/subscriptions.md",
	"docs/phase16.2-validation.md",
	"docs/phase16.3-validation.md",
	"docs/screenshots/loop-setup.png",
	"docs/screenshots/loop-setup-mobile.png",
	"docs/screenshots/loop-confirm.png",
	"docs/screenshots/loop-live.png",
	"docs/screenshots/loop-mobile.png",
	"docs/screenshots/native-auto.png",
	"docs/screenshots/native-route.png",
	"docs/screenshots/native-team.png",
	"docs/screenshots/native-confirm.png",
	"docs/screenshots/native-live.png",
	"docs/screenshots/native-mobile.png",
	"docs/screenshots/native-live-mobile.png",
	"docs/screenshots/pair.png",
	"docs/screenshots/pair-mobile.png",
	"docs/screenshots/pair-setup.png",
	"docs/screenshots/pair-confirm.png",
	"docs/screenshots/pair-confirm-mobile.png",
	"docs/screenshots/pair-challenge-mobile.png",
	"docs/screenshots/team.png",
	"docs/screenshots/team-auto.png",
	"docs/screenshots/team-setup.png",
	"docs/screenshots/team-review.png",
	"docs/screenshots/team-mobile.png",
	"docs/screenshots/team-review-mobile.png",
	"docs/screenshots/team-detail.png",
	"docs/screenshots/editor.png",
	"docs/screenshots/editor-mobile.png",
	"docs/screenshots/editor-assistant-mobile.png",
	"docs/screenshots/editor-review.png",
	"docs/screenshots/editor-command.png",
	"docs/screenshots/editor-terminal.png",
	"docs/screenshots/projects.png",
	"docs/screenshots/projects-mobile.png",
	"docs/screenshots/projects-empty.png",
	"docs/screenshots/projects-chat.png",
	"docs/screenshots/projects-chat-mobile.png",
	"docs/screenshots/projects-launch.png",
	"docs/screenshots/reliability.png",
	"docs/screenshots/reliability-mobile.png",
	"docs/screenshots/reliability-confirm.png",
	"docs/screenshots/reliability-recovery.png",
	"docs/screenshots/chat.png",
	"docs/screenshots/chat-mobile.png",
	"docs/screenshots/chat-switcher.png",
	"docs/scorecard.md",
	"docs/practice.md",
	"docs/releases.md",
	"docs/rollout.md",
	"docs/screenshots/claude-mobile.png",
	"docs/screenshots/claude.png",
	"docs/screenshots/codex-connected.png",
	"docs/screenshots/codex-mobile.png",
	"docs/screenshots/codex-recovery.png",
	"docs/screenshots/codex.png",
	"docs/screenshots/compare-mobile.png",
	"docs/screenshots/compare.png",
	"docs/screenshots/lab-mobile.png",
	"docs/screenshots/lab.png",
	"docs/screenshots/match.png",
	"docs/screenshots/match-mobile.png",
	"docs/screenshots/mobile.png",
	"docs/screenshots/overview.png",
	"docs/screenshots/practice.png",
	"docs/screenshots/practice-mobile.png",
	"docs/screenshots/outcomes-mobile.png",
	"docs/screenshots/outcomes.png",
	"docs/screenshots/rollout-mobile.png",
	"docs/screenshots/rollout.png",
	"docs/screenshots/scorecard.png",
	"docs/screenshots/scorecard-mobile.png",
	"docs/screenshots/tasks-mobile.png",
	"docs/screenshots/tasks.png",
	"docs/tasks.md",
	"examples/holdout.json",
	"examples/invoice.py",
	"examples/models.json",
	"examples/outcomes.py",
	"examples/router_choices.py",
	"examples/tasks.json",
	"examples/usability.json",
	"examples/invoice-expected.json",
	"examples/invoice-actual.json",
}

type manifest struct {
	SchemaVersion int        `json:"schema_version"`
	Version       string     `json:"version"`
	Artifacts     []artifact `json:"artifacts"`
}

type artifact struct {
	Platform string `json:"platform"`
	Filename string `json:"filename"`
	Size     int64  `json:"size_bytes"`
	SHA256   string `json:"sha256"`
}

var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (p platform) files() []string {
	files := []string{p.Binary}
	if p.Name == "windows-amd64" {
		files = append(files, "Start LLMR.cmd", "Start LLMR Chat.cmd", "Start LLMR Projects.cmd")
	}
	return append(files, commonAssets...)
}

func (p platform) archiveName(version string) string {
	return "llmr-" + version + "-" + p.Name + ".zip"
}

func (m manifest) encode() ([]byte, error) {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func (m manifest) validate() error {
	if m.SchemaVersion != schemaVersion || !versionPattern.MatchString(m.Version) || len(m.Artifacts) != len(platforms) {
		return errors.New("invalid release manifest version or platform count")
	}
	for i, p := range platforms {
		a := m.Artifacts[i]
		if a.Platform != p.Name || a.Filename != p.archiveName(m.Version) || a.Size <= 0 || !digestPattern.MatchString(a.SHA256) {
			return fmt.Errorf("invalid manifest entry for %s", p.Name)
		}
	}
	return nil
}

// Fixed relative names and non-symlink components protect the input and
// release trees. os.Root also confines opens beneath the designated directory.
func openRegular(root *os.Root, name string) (*os.File, error) {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		parent := strings.Join(parts[:i], "/")
		info, err := root.Lstat(parent)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s must be a directory", parent)
		}
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	openedInfo, err := file.Stat()
	if err != nil || !os.SameFile(info, openedInfo) {
		file.Close()
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	return file, nil
}

func readReleaseFile(root *os.Root, name string, maxSize int64) ([]byte, error) {
	file, err := openRegular(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readLimited(file, maxSize)
}

func makeArchive(source, dest *os.Root, p platform, name string, keyInfo os.FileInfo) error {
	file, err := dest.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(file)
	for _, name := range p.files() {
		if err := addArchiveFile(source, archive, name, name == p.Binary, keyInfo); err != nil {
			archive.Close()
			file.Close()
			return err
		}
	}
	return errors.Join(archive.Close(), file.Close())
}

func addArchiveFile(source *os.Root, archive *zip.Writer, name string, executable bool, keyInfo os.FileInfo) error {
	file, err := openRegular(source, name)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if os.SameFile(info, keyInfo) {
		return errors.New("signing key cannot be included in an archive")
	}
	if executable && info.Size() == 0 {
		return fmt.Errorf("empty executable %s", name)
	}
	header := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	if executable {
		header.SetMode(0755)
	} else {
		header.SetMode(0644)
	}
	writer, err := archive.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, file)
	return err
}

func hashFile(file *os.File) (int64, string, error) {
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return 0, "", err
	}
	return size, hex.EncodeToString(hash.Sum(nil)), nil
}

func fileDigest(root *os.Root, name string) (int64, string, error) {
	file, err := openRegular(root, name)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	return hashFile(file)
}

func writeReleaseFile(root *os.Root, name string, data []byte) error {
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	return writeAndClose(file, data)
}

func packageRelease(sourceDir, outDir, version, privatePath string) error {
	if !versionPattern.MatchString(version) {
		return errors.New("invalid release version")
	}
	keyInfo, err := os.Lstat(privatePath)
	if err != nil {
		return err
	}
	key, err := loadPrivateKey(privatePath)
	if err != nil {
		return err
	}
	source, err := os.OpenRoot(sourceDir)
	if err != nil {
		return err
	}
	defer source.Close()
	if err := os.Mkdir(outDir, 0755); err != nil {
		return err
	}
	dest, err := os.OpenRoot(outDir)
	if err != nil {
		os.Remove(outDir)
		return err
	}
	defer dest.Close()
	m := manifest{SchemaVersion: schemaVersion, Version: version}
	for _, p := range platforms {
		name := p.archiveName(version)
		if err := makeArchive(source, dest, p, name, keyInfo); err != nil {
			return fmt.Errorf("package %s: %w", p.Name, err)
		}
		size, digest, err := fileDigest(dest, name)
		if err != nil {
			return err
		}
		m.Artifacts = append(m.Artifacts, artifact{Platform: p.Name, Filename: name, Size: size, SHA256: digest})
	}
	data, err := m.encode()
	if err != nil {
		return err
	}
	if err := writeReleaseFile(dest, manifestName, data); err != nil {
		return err
	}
	return writeReleaseFile(dest, signatureName, ed25519.Sign(key, data))
}

func verifyRelease(dir, publicPath string) (string, error) {
	key, err := loadPublicKey(publicPath)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, err := readReleaseFile(root, manifestName, maxManifestSize)
	if err != nil {
		return "", err
	}
	signature, err := readReleaseFile(root, signatureName, ed25519.SignatureSize)
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(key, data, signature) {
		return "", errors.New("manifest signature verification failed")
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return "", err
	}
	canonical, err := m.encode()
	if err != nil || !bytes.Equal(data, canonical) {
		return "", errors.New("manifest encoding is not canonical")
	}
	if err := m.validate(); err != nil {
		return "", err
	}
	if err := verifyDirectory(root, m); err != nil {
		return "", err
	}
	for i, a := range m.Artifacts {
		if err := verifyArtifact(root, platforms[i], a); err != nil {
			return "", fmt.Errorf("verify %s: %w", a.Filename, err)
		}
	}
	return m.Version, nil
}

func verifyDirectory(root *os.Root, m manifest) error {
	expected := map[string]bool{manifestName: true, signatureName: true}
	for _, a := range m.Artifacts {
		expected[a.Filename] = true
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	if len(entries) != len(expected) {
		return errors.New("release directory has missing or extra files")
	}
	for _, entry := range entries {
		if !expected[entry.Name()] || !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected release entry %q", entry.Name())
		}
	}
	return nil
}

func verifyArtifact(root *os.Root, p platform, a artifact) error {
	file, err := openRegular(root, a.Filename)
	if err != nil {
		return err
	}
	defer file.Close()
	size, digest, err := hashFile(file)
	if err != nil {
		return err
	}
	if size != a.Size || digest != a.SHA256 {
		return errors.New("archive size or SHA-256 mismatch")
	}
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return err
	}
	expected := make(map[string]bool)
	for _, name := range p.files() {
		expected[name] = true
	}
	for _, entry := range archive.File {
		if !expected[entry.Name] || !entry.Mode().IsRegular() {
			return fmt.Errorf("unexpected archive entry %q", entry.Name)
		}
		delete(expected, entry.Name)
	}
	if len(expected) != 0 {
		return errors.New("archive missing required entries")
	}
	return nil
}
