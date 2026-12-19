package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatal(err)
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func releaseFixture(t *testing.T) (source, private, public string) {
	t.Helper()
	dir := t.TempDir()
	source = filepath.Join(dir, "source")
	private = filepath.Join(dir, "private.pem")
	public = filepath.Join(dir, "public.pem")
	for _, p := range platforms {
		for _, name := range p.files() {
			writeFixture(t, filepath.Join(source, name), []byte("fixture "+name))
		}
	}
	writeFixture(t, filepath.Join(source, ".env"), []byte("should not be packaged"))
	if err := generateKeys(private, public); err != nil {
		t.Fatal(err)
	}
	return source, private, public
}

func packageFixture(t *testing.T) (dir, private, public string) {
	t.Helper()
	source, private, public := releaseFixture(t)
	dir = filepath.Join(t.TempDir(), "release")
	if err := packageRelease(source, dir, "0.0.0-dev", private); err != nil {
		t.Fatal(err)
	}
	return dir, private, public
}

func TestKeyGenerationExclusive(t *testing.T) {
	dir := t.TempDir()
	private := filepath.Join(dir, "private.pem")
	public := filepath.Join(dir, "public.pem")
	if err := generateKeys(private, public); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(private)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 {
			t.Fatalf("private key permission = %o", info.Mode().Perm())
		}
	}
	beforePrivate := readFixture(t, private)
	beforePublic := readFixture(t, public)
	if err := generateKeys(private, public); err == nil {
		t.Fatal("overwrote existing key")
	}
	secondPrivate := filepath.Join(dir, "second-private.pem")
	if err := generateKeys(secondPrivate, public); err == nil {
		t.Fatal("overwrote existing public key")
	}
	if _, err := os.Stat(secondPrivate); !os.IsNotExist(err) {
		t.Fatal("left behind private key from incomplete key generation")
	}
	if !bytes.Equal(readFixture(t, private), beforePrivate) || !bytes.Equal(readFixture(t, public), beforePublic) {
		t.Fatal("changed original keypair")
	}
}

func TestPackageDeterministicAndVerified(t *testing.T) {
	source, private, public := releaseFixture(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	const version = "1.2.3-dev"
	if err := packageRelease(source, first, version, private); err != nil {
		t.Fatal(err)
	}
	if err := packageRelease(source, first, version, private); err == nil {
		t.Fatal("overwrote existing release")
	}
	for _, p := range platforms {
		if err := os.Chtimes(filepath.Join(source, p.Binary), time.Now(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := packageRelease(source, second, version, private); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(first)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Fatalf("release directory contains %d entries", len(entries))
	}
	for _, entry := range entries {
		if !bytes.Equal(readFixture(t, filepath.Join(first, entry.Name())), readFixture(t, filepath.Join(second, entry.Name()))) {
			t.Fatalf("%s is not deterministic", entry.Name())
		}
	}
	if got, err := verifyRelease(first, public); err != nil || got != version {
		t.Fatalf("verify %q: %v", got, err)
	}
	for _, p := range platforms {
		archive, err := zip.OpenReader(filepath.Join(first, p.archiveName(version)))
		if err != nil {
			t.Fatal(err)
		}
		if len(archive.File) != len(p.files()) {
			t.Errorf("%s unexpected entry count", p.Name)
		}
		for _, entry := range archive.File {
			wantMode := os.FileMode(0644)
			if entry.Name == p.Binary {
				wantMode = 0755
			}
			if entry.Mode().Perm() != wantMode {
				t.Errorf("%s mode %o, want %o", entry.Name, entry.Mode().Perm(), wantMode)
			}
			file, err := entry.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(file)
			file.Close()
			if err != nil || string(data) != "fixture "+entry.Name {
				t.Errorf("unexpected contents in %s: %q, %v", entry.Name, data, err)
			}
		}
		archive.Close()
	}
}

func resign(t *testing.T, dir, private string, data []byte) {
	t.Helper()
	key, err := loadPrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, manifestName), data)
	writeFixture(t, filepath.Join(dir, signatureName), ed25519.Sign(key, data))
}

func loadManifest(t *testing.T, dir string) manifest {
	t.Helper()
	var m manifest
	if err := json.Unmarshal(readFixture(t, filepath.Join(dir, manifestName)), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func resignManifest(t *testing.T, dir, private string, m manifest) {
	t.Helper()
	data, err := m.encode()
	if err != nil {
		t.Fatal(err)
	}
	resign(t, dir, private, data)
}

func TestVerifyRejectsTampering(t *testing.T) {
	t.Run("wrong public key", func(t *testing.T) {
		dir, _, _ := packageFixture(t)
		_, _, public := releaseFixture(t)
		if _, err := verifyRelease(dir, public); err == nil {
			t.Fatal("accepted incorrect public key")
		}
	})
	tests := []struct {
		name   string
		change func(*testing.T, string, string)
	}{
		{"manifest changed", func(t *testing.T, dir, _ string) {
			path := filepath.Join(dir, manifestName)
			writeFixture(t, path, append(readFixture(t, path), ' '))
		}},
		{"signature changed", func(t *testing.T, dir, _ string) {
			path := filepath.Join(dir, signatureName)
			data := readFixture(t, path)
			data[0] ^= 1
			writeFixture(t, path, data)
		}},
		{"archive changed", func(t *testing.T, dir, _ string) {
			path := filepath.Join(dir, platforms[0].archiveName("0.0.0-dev"))
			data := readFixture(t, path)
			data[10] ^= 1
			writeFixture(t, path, data)
		}},
		{"missing archive", func(t *testing.T, dir, _ string) {
			if err := os.Remove(filepath.Join(dir, platforms[2].archiveName("0.0.0-dev"))); err != nil {
				t.Fatal(err)
			}
		}},
		{"extra archive", func(t *testing.T, dir, _ string) {
			writeFixture(t, filepath.Join(dir, "unsigned.zip"), []byte("extra"))
		}},
		{"signed path traversal", func(t *testing.T, dir, private string) {
			m := loadManifest(t, dir)
			m.Artifacts[0].Filename = "../outside.zip"
			resignManifest(t, dir, private, m)
		}},
		{"signed Windows path traversal", func(t *testing.T, dir, private string) {
			m := loadManifest(t, dir)
			m.Artifacts[0].Filename = "..\\outside.zip"
			resignManifest(t, dir, private, m)
		}},
		{"signed duplicate key", func(t *testing.T, dir, private string) {
			data := readFixture(t, filepath.Join(dir, manifestName))
			resign(t, dir, private, bytes.Replace(data, []byte(`"schema_version": 1,`),
				[]byte(`"schema_version": 1, "schema_version": 1,`), 1))
		}},
		{"signed incomplete manifest", func(t *testing.T, dir, private string) {
			m := loadManifest(t, dir)
			m.Artifacts = m.Artifacts[:2]
			resignManifest(t, dir, private, m)
		}},
		{"signed malicious ZIP entry", func(t *testing.T, dir, private string) {
			m := loadManifest(t, dir)
			var buffer bytes.Buffer
			archive := zip.NewWriter(&buffer)
			for _, name := range append(platforms[0].files(), "../outside.txt") {
				writer, err := archive.Create(name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := writer.Write([]byte("fixture")); err != nil {
					t.Fatal(err)
				}
			}
			if err := archive.Close(); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, filepath.Join(dir, m.Artifacts[0].Filename), buffer.Bytes())
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			m.Artifacts[0].Size, m.Artifacts[0].SHA256, err = fileDigest(root, m.Artifacts[0].Filename)
			root.Close()
			if err != nil {
				t.Fatal(err)
			}
			resignManifest(t, dir, private, m)
		}},
		{"symlink archive", func(t *testing.T, dir, _ string) {
			path := filepath.Join(dir, platforms[0].archiveName("0.0.0-dev"))
			target := filepath.Join(t.TempDir(), "archive.zip")
			writeFixture(t, target, readFixture(t, path))
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Skipf("cannot create symlink: %v", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, private, public := packageFixture(t)
			tt.change(t, dir, private)
			if _, err := verifyRelease(dir, public); err == nil {
				t.Fatal("accepted invalid release")
			}
		})
	}
}

func TestPackageRejectsInvalidSourceAndVersion(t *testing.T) {
	source, private, _ := releaseFixture(t)
	dir := t.TempDir()
	for _, version := range []string{"../escape", "a/b", "a\\b", "a:stream", "", ".."} {
		if err := packageRelease(source, filepath.Join(dir, "release"), version, private); err == nil {
			t.Errorf("accepted invalid version %q", version)
		}
	}
	path := filepath.Join(source, "README.md")
	target := filepath.Join(dir, "outside.txt")
	writeFixture(t, target, []byte("outside"))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := packageRelease(source, filepath.Join(dir, "missing"), "0.0.0-dev", private); err == nil {
		t.Fatal("accepted missing source file")
	}
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		if err := packageRelease(source, filepath.Join(dir, "symlink"), "0.0.0-dev", private); err == nil {
			t.Fatal("accepted symlinked source file")
		}
	})
}

func TestPackageRejectsSigningKeyAsAsset(t *testing.T) {
	source, private, _ := releaseFixture(t)
	path := filepath.Join(source, "README.md")
	writeFixture(t, path, readFixture(t, private))
	if err := packageRelease(source, filepath.Join(t.TempDir(), "release"), "0.0.0-dev", path); err == nil {
		t.Fatal("included the signing key in the package")
	}
}
