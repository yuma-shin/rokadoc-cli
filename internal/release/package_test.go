package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type archivedFile struct {
	data string
	mode os.FileMode
}

func TestReleasePackageContents_REQ_006(t *testing.T) {
	dist := t.TempDir()
	files := map[string]string{
		"rokadoc-cli-windows-amd64.exe": "windows binary",
		"rokadoc-cli-darwin-arm64":      "macos binary",
		"rokadoc-cli-linux-amd64":       "linux binary",
		"LICENSE":                       "project license\n",
		"THIRD-PARTY-NOTICES.txt":       "license notices\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dist, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	binaries := []string{"rokadoc-cli-windows-amd64.exe", "rokadoc-cli-darwin-arm64", "rokadoc-cli-linux-amd64"}
	if err := packageBinaries(dist, binaries); err != nil {
		t.Fatal(err)
	}
	packageDir := filepath.Join(dist, "packages")
	var expectedSums strings.Builder
	for _, tc := range []struct {
		archive, executable, data string
		read                      func(*testing.T, string) map[string]archivedFile
	}{
		{"rokadoc-cli-windows-amd64.zip", "rokadoc-cli.exe", "windows binary", readZipPackage},
		{"rokadoc-cli-darwin-arm64.tar.gz", "rokadoc-cli", "macos binary", readTarPackage},
		{"rokadoc-cli-linux-amd64.tar.gz", "rokadoc-cli", "linux binary", readTarPackage},
	} {
		path := filepath.Join(packageDir, tc.archive)
		want := map[string]archivedFile{
			tc.executable:             {tc.data, 0o755},
			"LICENSE":                 {"project license\n", 0o644},
			"THIRD-PARTY-NOTICES.txt": {"license notices\n", 0o644},
		}
		if got := tc.read(t, path); !reflect.DeepEqual(got, want) {
			t.Errorf("%s contains %v, want %v", tc.archive, got, want)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&expectedSums, "%x  %s\n", sha256.Sum256(data), tc.archive)
	}
	// A rerun for the same binaries must produce matching release-asset digests.
	if err := packageBinaries(dist, binaries); err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile(filepath.Join(packageDir, "SHA256SUMS"))
	if err != nil || string(sums) != expectedSums.String() {
		t.Fatalf("package checksums = %q, want %q, error = %v", sums, expectedSums.String(), err)
	}
}

func readZipPackage(t *testing.T, path string) map[string]archivedFile {
	t.Helper()
	archive, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	files := make(map[string]archivedFile)
	for _, entry := range archive.File {
		reader, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name] = archivedFile{string(data), entry.Mode().Perm()}
	}
	return files
}

func readTarPackage(t *testing.T, path string) map[string]archivedFile {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	archive := tar.NewReader(reader)
	files := make(map[string]archivedFile)
	for {
		entry, err := archive.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name] = archivedFile{string(data), entry.FileInfo().Mode().Perm()}
	}
}
