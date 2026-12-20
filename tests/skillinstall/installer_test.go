// Package skillinstall tests the native installers shipped with the rokadoc skill.
package skillinstall

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const fixtureBinary = "test-only rokadoc-cli executable bytes\n"

func TestMain(m *testing.M) {
	if fixture := os.Getenv("ROKADOC_TEST_DOWNLOAD"); fixture != "" && filepath.Base(os.Args[0]) == curlBinary() {
		if err := fakeDownload(fixture, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("Release download fixture")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeDownload(fixture string, args []string) error {
	version, err := os.ReadFile(filepath.Join(fixture, "version"))
	if err != nil {
		return err
	}
	wantPrefix := []string{"--proto", "=https", "--proto-redir", "=https", "--tlsv1.2", "-fsSL", "--output"}
	if len(args) != len(wantPrefix)+3 || !reflect.DeepEqual(args[:len(wantPrefix)], wantPrefix) || args[len(wantPrefix)+1] != "--" {
		return fmt.Errorf("unexpected curl invocation: %q", args)
	}
	dest := args[len(wantPrefix)]
	url := args[len(wantPrefix)+2]
	base := "https://github.com/yuma-shin/rokadoc-cli/releases/download/v" + strings.TrimSpace(string(version)) + "/"
	asset, ok := strings.CutPrefix(url, base)
	if !ok || (asset != archiveName() && asset != "SHA256SUMS") || filepath.Base(dest) != asset {
		return fmt.Errorf("unexpected curl target: url=%q dest=%q", url, dest)
	}
	data, err := os.ReadFile(filepath.Join(fixture, asset))
	if err != nil {
		return err
	}
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(fixture, "downloaded"), nil, 0o600)
}

func TestSkillInstaller_REQ_008(t *testing.T) {
	for _, tc := range []struct{ name, output string }{
		{"reuses a CLI on PATH", "existing executable"},
		{"installs the pinned release and reuses it", fixtureBinary},
		{"rejects archive with a bad checksum", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			fixture := filepath.Join(root, "fixtures")
			if err := os.Mkdir(fixture, 0o755); err != nil {
				t.Fatal(err)
			}
			scripts, err := filepath.Abs(filepath.Join("..", "..", "plugins", "rokadoc", "skills", "rokadoc", "scripts"))
			if err != nil {
				t.Fatal(err)
			}
			input := filepath.Join(root, "bin")
			if err := os.Mkdir(input, 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.output == "existing executable" {
				writeFile(t, filepath.Join(input, binaryName()), []byte(tc.output), 0o755)
			}
			makeDownloadFixture(t, scripts, fixture, input, tc.output == "")
			installed := installationPath(root)
			stdout, stderr, err := runInstaller(t, scripts, fixture, input, root)
			marker := filepath.Join(fixture, "downloaded")
			if tc.output == "" {
				if err == nil || stdout != "" || !strings.Contains(stderr, "checksum mismatch") {
					t.Fatalf("bad checksum must fail, got stdout %q, stderr %q, error %v", stdout, stderr, err)
				}
				if _, err := os.Stat(installed); !os.IsNotExist(err) {
					t.Fatalf("unverified CLI was installed: %v", err)
				}
				return
			}
			wantPath := installed
			if tc.output == "existing executable" {
				wantPath = filepath.Join(input, binaryName())
			}
			if err != nil || strings.TrimSpace(stdout) != wantPath {
				t.Fatalf("expected CLI path %q, got stdout %q, stderr %q, error %v", wantPath, stdout, stderr, err)
			}
			b, err := os.ReadFile(wantPath)
			if err != nil || string(b) != tc.output {
				t.Fatalf("CLI file contains %q, error %v", b, err)
			}
			if wantPath == installed {
				if err := os.Remove(marker); err != nil {
					t.Fatalf("first use must download the CLI: %v", err)
				}
				again, stderr, err := runInstaller(t, scripts, fixture, input, root)
				if err != nil || again != stdout {
					t.Fatalf("second use must reuse the installed CLI: %q, %q, %v", again, stderr, err)
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("an existing CLI should not need a download: %v", err)
			}
		})
	}
}

func runInstaller(t *testing.T, scripts, fixture, input, root string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "sh", filepath.Join(scripts, "ensure-cli.sh"))
	if runtime.GOOS == "windows" {
		command = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-File", filepath.Join(scripts, "ensure-cli.ps1"))
	}
	var path = []string{input}
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		if _, err := os.Stat(filepath.Join(directory, binaryName())); os.IsNotExist(err) && filepath.IsAbs(directory) {
			path = append(path, directory)
		}
	}
	command.Env = append(command.Environ(), "PATH="+strings.Join(path, string(os.PathListSeparator)), "LOCALAPPDATA="+root, "XDG_DATA_HOME="+root, "ROKADOC_TEST_DOWNLOAD="+fixture)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	return stdout.String(), stderr.String(), err
}

func makeDownloadFixture(t *testing.T, scripts, fixture, input string, corrupt bool) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(input, curlBinary()), data, 0o755)
	version, err := os.ReadFile(filepath.Join(scripts, "cli-version.txt"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fixture, "version"), version, 0o600)
	archive := binaryArchive(t)
	writeFile(t, filepath.Join(fixture, archiveName()), archive, 0o600)
	checksum := sha256.Sum256(archive)
	if corrupt {
		checksum = [sha256.Size]byte{}
	}
	writeFile(t, filepath.Join(fixture, "SHA256SUMS"), fmt.Appendf(nil, "%x  %s\n", checksum, archiveName()), 0o600)
}

func binaryArchive(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if runtime.GOOS == "windows" {
		archive := zip.NewWriter(&out)
		file, err := archive.Create(binaryName())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, fixtureBinary); err != nil {
			t.Fatal(err)
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		compressed := gzip.NewWriter(&out)
		archive := tar.NewWriter(compressed)
		if err := archive.WriteHeader(&tar.Header{Name: binaryName(), Mode: 0o755, Size: int64(len(fixtureBinary))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(archive, fixtureBinary); err != nil {
			t.Fatal(err)
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := compressed.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out.Bytes()
}

func writeFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func installationPath(root string) string {
	return filepath.Join(root, "rokadoc-cli", "bin", binaryName())
}

func curlBinary() string {
	if runtime.GOOS == "windows" {
		return "curl.exe"
	}
	return "curl"
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "rokadoc-cli.exe"
	}
	return "rokadoc-cli"
}

func archiveName() string {
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	return "rokadoc-cli-" + runtime.GOOS + "-" + runtime.GOARCH + ext
}
