package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDesktopExtensionContents_REQ_014(t *testing.T) {
	dist := t.TempDir()
	for name, body := range map[string]string{
		"rokadoc-cli-windows-amd64.exe": "windows binary",
		"rokadoc-cli-darwin-arm64":      "macos binary",
		"rokadoc-cli-linux-amd64":       "linux binary",
		"LICENSE":                       "project license\n",
		"THIRD-PARTY-NOTICES.txt":       "license notices\n",
	} {
		if err := os.WriteFile(filepath.Join(dist, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	binaries := []string{"rokadoc-cli-windows-amd64.exe", "rokadoc-cli-darwin-arm64", "rokadoc-cli-linux-amd64"}
	build := func() string {
		t.Helper()
		if err := packageBinaries(dist, binaries); err != nil {
			t.Fatal(err)
		}
		if err := packageExtensions(dist, binaries, "1.2.3"); err != nil {
			t.Fatal(err)
		}
		sums, err := os.ReadFile(filepath.Join(dist, "packages", "SHA256SUMS"))
		if err != nil {
			t.Fatal(err)
		}
		return string(sums)
	}
	sums := build()
	for _, tc := range []struct{ bundle, executable, data, platform string }{
		{"rokadoc-cli-windows-amd64.mcpb", "server/rokadoc-cli.exe", "windows binary", "win32"},
		{"rokadoc-cli-darwin-arm64.mcpb", "server/rokadoc-cli", "macos binary", "darwin"},
	} {
		path := filepath.Join(dist, "packages", tc.bundle)
		files := readZipPackage(t, path)
		var manifest struct {
			ManifestVersion string `json:"manifest_version"`
			Name, Version   string
			Server          struct {
				Type       string
				EntryPoint string `json:"entry_point"`
				Config     struct {
					Command string
					Args    []string
				} `json:"mcp_config"`
			}
			Compatibility struct{ Platforms []string }
		}
		if err := json.Unmarshal([]byte(files["manifest.json"].data), &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.ManifestVersion != "0.3" || manifest.Name != "rokadoc-cli" || manifest.Version != "1.2.3" || manifest.Server.Type != "binary" ||
			manifest.Server.EntryPoint != tc.executable || manifest.Server.Config.Command != "${__dirname}/"+tc.executable ||
			!reflect.DeepEqual(manifest.Server.Config.Args, []string{"mcp", "serve"}) || !reflect.DeepEqual(manifest.Compatibility.Platforms, []string{tc.platform}) {
			t.Errorf("%s: manifest = %+v", tc.bundle, manifest)
		}
		delete(files, "manifest.json")
		want := map[string]archivedFile{
			tc.executable:             {tc.data, 0o755},
			"LICENSE":                 {"project license\n", 0o644},
			"THIRD-PARTY-NOTICES.txt": {"license notices\n", 0o644},
		}
		if !reflect.DeepEqual(files, want) {
			t.Errorf("%s contains %v, want %v", tc.bundle, files, want)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if line := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), tc.bundle); strings.Count(sums, line) != 1 {
			t.Errorf("SHA256SUMS lacks %q", line)
		}
	}
	// Claude Desktop extensions target Windows and macOS.
	if _, err := os.Stat(filepath.Join(dist, "packages", "rokadoc-cli-linux-amd64.mcpb")); !os.IsNotExist(err) {
		t.Errorf("unexpected Linux extension: %v", err)
	}
	if again := build(); again != sums {
		t.Error("a rerun changed the checksums")
	}
}
