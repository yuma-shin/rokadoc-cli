// Package userinstall tests the standalone install.ps1 and install.sh scripts.
package userinstall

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
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if fixture := os.Getenv("ROKADOC_USER_INSTALL_FIXTURE"); fixture != "" && filepath.Base(os.Args[0]) == curlBinary() {
		if err := fakeDownload(fixture, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeDownload(fixture string, args []string) error {
	wantPrefix := []string{"--proto", "=https", "--proto-redir", "=https", "--tlsv1.2", "-fsSL", "--output"}
	if len(args) != len(wantPrefix)+3 || !reflect.DeepEqual(args[:len(wantPrefix)], wantPrefix) || args[len(wantPrefix)+1] != "--" {
		return fmt.Errorf("unexpected curl invocation: %q", args)
	}
	dest := args[len(wantPrefix)]
	url := args[len(wantPrefix)+2]
	expectedBase, err := os.ReadFile(filepath.Join(fixture, "base_url"))
	if err != nil {
		return err
	}
	base := strings.TrimSpace(string(expectedBase)) + "/"
	asset, ok := strings.CutPrefix(url, base)
	if !ok || (asset != archiveName() && asset != "SHA256SUMS") || filepath.Base(dest) != asset {
		return fmt.Errorf("unexpected curl target: url=%q dest=%q wantBase=%q", url, dest, base)
	}
	data, err := os.ReadFile(filepath.Join(fixture, asset))
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o600)
}

func TestStandaloneInstaller_REQ_007(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	fixtureDir := filepath.Join(root, "fixture")
	homeDir := filepath.Join(root, "home")
	for _, dir := range []string{binDir, fixtureDir, homeDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	installFakeCurl(t, binDir)

	installed := installationPath(homeDir)

	// 1. Fresh install using latest release URL.
	prepareFixture(t, fixtureDir, "https://github.com/yuma-shin/rokadoc-cli/releases/latest/download", "v1-binary\n", false)
	stdout, stderr, err := runInstaller(t, repoRoot, fixtureDir, binDir, homeDir, "", true)
	if err != nil {
		t.Fatalf("fresh install failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	assertFileContent(t, installed, "v1-binary\n")

	// 2. Upgrade existing binary with explicit version.
	prepareFixture(t, fixtureDir, "https://github.com/yuma-shin/rokadoc-cli/releases/download/v1.2.3", "v2-binary\n", false)
	stdout, stderr, err = runInstaller(t, repoRoot, fixtureDir, binDir, homeDir, "1.2.3", true)
	if err != nil {
		t.Fatalf("upgrade install failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	assertFileContent(t, installed, "v2-binary\n")

	// 3. Corrupted checksum must fail and preserve the existing binary.
	prepareFixture(t, fixtureDir, "https://github.com/yuma-shin/rokadoc-cli/releases/download/v1.2.4", "bad-binary\n", true)
	stdout, stderr, err = runInstaller(t, repoRoot, fixtureDir, binDir, homeDir, "v1.2.4", true)
	if err == nil || !strings.Contains(stderr, "checksum mismatch") {
		t.Fatalf("bad checksum must fail, got stdout=%q stderr=%q err=%v", stdout, stderr, err)
	}
	assertFileContent(t, installed, "v2-binary\n")

	// 4. On Unix, verify idempotent PATH update in ~/.zshrc when not on PATH.
	if runtime.GOOS != "windows" {
		prepareFixture(t, fixtureDir, "https://github.com/yuma-shin/rokadoc-cli/releases/latest/download", "v3-binary\n", false)
		for run := 1; run <= 2; run++ {
			stdout, stderr, err = runInstaller(t, repoRoot, fixtureDir, binDir, homeDir, "", false)
			if err != nil {
				t.Fatalf("PATH update run %d failed: %v\nstdout: %s\nstderr: %s", run, err, stdout, stderr)
			}
		}
		profileData, err := os.ReadFile(filepath.Join(homeDir, ".zshrc"))
		if err != nil {
			t.Fatal(err)
		}
		const wantLine = `export PATH="$HOME/.local/bin:$PATH"`
		if count := strings.Count(string(profileData), wantLine); count != 1 {
			t.Fatalf("expected %q once in .zshrc, got %d:\n%s", wantLine, count, profileData)
		}

		xdgHome := filepath.Join(root, "data $CACHE 'local'")
		xdgEnv := "XDG_DATA_HOME=" + xdgHome
		for run := 1; run <= 2; run++ {
			stdout, stderr, err = runInstaller(t, repoRoot, fixtureDir, binDir, homeDir, "", false, xdgEnv)
			if err != nil {
				t.Fatalf("XDG install run %d failed: %v\nstdout: %s\nstderr: %s", run, err, stdout, stderr)
			}
		}
		xdgBin := filepath.Join(xdgHome, "rokadoc-cli", "bin")
		assertFileContent(t, filepath.Join(xdgBin, binaryName()), "v3-binary\n")
		cmd := exec.CommandContext(t.Context(), "sh", "-c", `. "$HOME/.zshrc" && printf '%s\n' "$PATH"`)
		cmd.Env = append(cmd.Environ(), "HOME="+homeDir)
		output, err := cmd.CombinedOutput()
		path := strings.Split(strings.TrimSpace(string(output)), string(os.PathListSeparator))
		if err != nil || path[0] != xdgBin || slices.Contains(path[1:], xdgBin) {
			t.Fatalf("expected the literal XDG directory %q once at the start of PATH, got %q: %v", xdgBin, output, err)
		}
	}
}

func runInstaller(t *testing.T, repoRoot, fixtureDir, binDir, homeDir, version string, noModifyPath bool, extraEnv ...string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(repoRoot, "install.ps1"))
	} else {
		cmd = exec.CommandContext(ctx, "sh", filepath.Join(repoRoot, "install.sh"))
	}

	env := []string{
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"ROKADOC_USER_INSTALL_FIXTURE=" + fixtureDir,
		"ROKADOC_VERSION=" + version,
	}
	if runtime.GOOS == "windows" {
		env = append(env, "LOCALAPPDATA="+homeDir)
	} else {
		env = append(env, "HOME="+homeDir, "XDG_DATA_HOME=", "SHELL=/bin/zsh")
	}
	if noModifyPath {
		env = append(env, "ROKADOC_NO_MODIFY_PATH=1")
	} else {
		env = append(env, "ROKADOC_NO_MODIFY_PATH=0")
	}
	cmd.Env = append(append(os.Environ(), env...), extraEnv...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func installFakeCurl(t *testing.T, binDir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, curlBinary()), data, 0o755); err != nil {
		t.Fatal(err)
	}
}

func prepareFixture(t *testing.T, fixtureDir, baseURL, payload string, corrupt bool) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(fixtureDir, "base_url"), []byte(baseURL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := buildArchive(t, payload)
	if err := os.WriteFile(filepath.Join(fixtureDir, archiveName()), archive, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(archive)
	if corrupt {
		sum = [sha256.Size]byte{}
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, "SHA256SUMS"), fmt.Appendf(nil, "%x  %s\n", sum, archiveName()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func buildArchive(t *testing.T, payload string) []byte {
	t.Helper()
	var out bytes.Buffer
	if runtime.GOOS == "windows" {
		zw := zip.NewWriter(&out)
		f, err := zw.Create(binaryName())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, payload); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		gw := gzip.NewWriter(&out)
		tw := tar.NewWriter(gw)
		if err := tw.WriteHeader(&tar.Header{Name: binaryName(), Mode: 0o755, Size: int64(len(payload))}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, payload); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return out.Bytes()
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("%s content = %q, want %q", path, got, want)
	}
}

func installationPath(homeDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(homeDir, "rokadoc-cli", "bin", binaryName())
	}
	return filepath.Join(homeDir, ".local", "bin", binaryName())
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
