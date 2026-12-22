package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// packageExtensions adds Claude Desktop extensions (MCP Bundles) for Windows and
// macOS to the packages and checksums that packageBinaries created. The manifest
// selects an OS but not a CPU, so each architecture has its own bundle.
// https://github.com/modelcontextprotocol/mcpb/blob/main/MANIFEST.md
func packageExtensions(dist string, binaries []string, version string) (err error) {
	output := filepath.Join(dist, "packages")
	// #nosec G304 -- The release builder supplies the distribution directory and a fixed license filename.
	license, err := os.ReadFile(filepath.Join(dist, licenseName))
	if err != nil {
		return err
	}
	// #nosec G304 -- The release builder supplies the distribution directory and a fixed notice filename.
	notices, err := os.ReadFile(filepath.Join(dist, noticesName))
	if err != nil {
		return err
	}
	// #nosec G302 G304 -- packageBinaries created this public checksum file at a fixed path.
	sums, err := os.OpenFile(filepath.Join(output, "SHA256SUMS"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, sums.Close()) }()
	for _, binary := range binaries {
		target, windows := strings.CutSuffix(binary, ".exe")
		platform, executable := "darwin", "server/rokadoc-cli"
		switch {
		case windows:
			platform, executable = "win32", "server/rokadoc-cli.exe"
		case !strings.HasPrefix(target, "rokadoc-cli-darwin-"):
			continue
		}
		manifest, err := extensionManifest(version, platform, executable)
		if err != nil {
			return err
		}
		// #nosec G304 -- The release builder generates binary names from the supported OS and CPU list.
		data, err := os.ReadFile(filepath.Join(dist, binary))
		if err != nil {
			return err
		}
		name := target + ".mcpb"
		path := filepath.Join(output, name)
		entries := []packageEntry{
			{"manifest.json", 0o644, manifest},
			{executable, 0o755, data},
			{licenseName, 0o644, license},
			{noticesName, 0o644, notices},
		}
		if err := writePackage(path, entries, writeZip); err != nil {
			return fmt.Errorf("package %s: %w", name, err)
		}
		digest, err := checksum(path)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(sums, "%x  %s\n", digest, name); err != nil {
			return err
		}
	}
	return nil
}

func extensionManifest(version, platform, executable string) ([]byte, error) {
	const repository = "https://github.com/yuma-shin/rokadoc-cli"
	return json.MarshalIndent(map[string]any{
		"manifest_version": "0.3",
		"name":             "rokadoc-cli",
		"display_name":     "rokadoc",
		"version":          version,
		"description":      "Search, convert and manage rokadoc documents and workflows with the credentials saved by rokadoc-cli.",
		"long_description": "Sign in first by running `rokadoc-cli auth login` in a terminal. The extension reads those credentials from the OS keyring.",
		"author":           map[string]string{"name": "rokadoc-cli contributors", "url": repository},
		"repository":       map[string]string{"type": "git", "url": repository},
		"documentation":    repository + "#readme",
		"support":          repository + "/issues",
		"license":          "MIT",
		"privacy_policies": []string{"https://www.ntt.com/about-us/hp/privacy.html"},
		"server": map[string]any{
			"type":        "binary",
			"entry_point": executable,
			"mcp_config": map[string]any{
				"command": "${__dirname}/" + executable,
				"args":    []string{"mcp", "serve"},
				"env":     map[string]string{},
			},
		},
		"tools_generated": true,
		"compatibility":   map[string]any{"platforms": []string{platform}},
	}, "", "  ")
}
