// Command release builds and packages the six supported binaries.
package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	if err := build(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build() error {
	goBinary, err := exec.LookPath("go")
	if err != nil {
		return fmt.Errorf("locate the Go toolchain: %w", err)
	}
	goRoot, err := goCommand(goBinary, nil, "env", "GOROOT").Output()
	if err != nil {
		return fmt.Errorf("locate Go license notices: %w", err)
	}
	const dist = "dist"
	// #nosec G301 -- This directory holds public release artifacts.
	if err := os.MkdirAll(dist, 0o755); err != nil {
		return fmt.Errorf("create the distribution directory: %w", err)
	}
	modules := map[string]string{"Go": strings.TrimSpace(string(goRoot))}
	var sums strings.Builder
	var binaries []string
	for _, goos := range []string{"windows", "darwin", "linux"} {
		for _, arch := range []string{"amd64", "arm64"} {
			env := append(os.Environ(), "GOOS="+goos, "GOARCH="+arch, "CGO_ENABLED=0")
			name := "rokadoc-cli-" + goos + "-" + arch
			if goos == "windows" {
				name += ".exe"
			}
			output := filepath.Join(dist, name)
			fmt.Fprintln(os.Stderr, "Building", output)
			cmd := goCommand(goBinary, env, "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", output, ".")
			cmd.Stdout = os.Stdout
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("build %s: %w", name, err)
			}
			const format = `{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}{{"\t"}}{{.Module.Dir}}{{end}}{{end}}`
			deps, err := goCommand(goBinary, env, "list", "-buildvcs=false", "-deps", "-f", format, ".").Output()
			if err != nil {
				return fmt.Errorf("list dependencies for %s: %w", name, err)
			}
			for _, line := range strings.Split(string(deps), "\n") {
				if module, dir, ok := strings.Cut(line, "\t"); ok {
					modules[module] = strings.TrimSpace(dir)
				}
			}
			digest, err := checksum(output)
			if err != nil {
				return fmt.Errorf("checksum %s: %w", name, err)
			}
			fmt.Fprintf(&sums, "%x  %s\n", digest, name)
			binaries = append(binaries, name)
		}
	}
	if err := writeNotices(filepath.Join(dist, noticesName), modules); err != nil {
		return fmt.Errorf("generate third-party notices: %w", err)
	}
	// #nosec G306 -- The release checksums are public metadata.
	if err := os.WriteFile(filepath.Join(dist, "SHA256SUMS"), []byte(sums.String()), 0o644); err != nil {
		return fmt.Errorf("write binary checksums: %w", err)
	}
	license, err := os.ReadFile(licenseName)
	if err != nil {
		return fmt.Errorf("read the project license: %w", err)
	}
	// #nosec G306 G703 -- The public license is written to the fixed path dist/LICENSE.
	if err := os.WriteFile(filepath.Join(dist, licenseName), license, 0o644); err != nil {
		return fmt.Errorf("copy the project license into the distribution directory: %w", err)
	}
	if err := packageBinaries(dist, binaries); err != nil {
		return fmt.Errorf("generate distribution archives: %w", err)
	}
	version, err := os.ReadFile("plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt")
	if err != nil {
		return fmt.Errorf("read the CLI version: %w", err)
	}
	if err := packageExtensions(dist, binaries, strings.TrimSpace(string(version))); err != nil {
		return fmt.Errorf("generate Claude Desktop extensions: %w", err)
	}
	return nil
}

func goCommand(binary string, env []string, args ...string) *exec.Cmd {
	// #nosec G204 -- The executable comes from LookPath("go"); the release builder supplies the arguments.
	cmd := exec.Command(binary, args...)
	cmd.Env = env
	cmd.Stderr = os.Stderr
	return cmd
}

func checksum(path string) ([]byte, error) {
	// #nosec G304 -- Callers supply only the generated release binary and package paths.
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return nil, err
	}
	return hash.Sum(nil), nil
}

func writeNotices(path string, modules map[string]string) error {
	names := make([]string, 0, len(modules))
	for name := range modules {
		names = append(names, name)
	}
	sort.Strings(names)
	var notices strings.Builder
	for _, name := range names {
		entries, err := os.ReadDir(modules[name])
		if err != nil {
			return err
		}
		found := false
		for _, entry := range entries {
			filename := entry.Name()
			prefix, _, _ := strings.Cut(strings.ToUpper(filename), ".")
			if entry.IsDir() || prefix != "LICENSE" && prefix != "LICENCE" && prefix != "COPYING" && prefix != "NOTICE" && prefix != "PATENTS" {
				continue
			}
			// #nosec G304 -- The Go tool reports the module directories; only license and notice entries are read.
			content, err := os.ReadFile(filepath.Join(modules[name], filename))
			if err != nil {
				return err
			}
			fmt.Fprintf(&notices, "\n===== %s / %s =====\n\n%s\n", name, filename, content)
			found = true
		}
		if !found {
			return fmt.Errorf("no license notice found for %s", name)
		}
	}
	// #nosec G306 -- The generated third-party notices are included in public packages.
	return os.WriteFile(path, []byte(notices.String()), 0o644)
}
