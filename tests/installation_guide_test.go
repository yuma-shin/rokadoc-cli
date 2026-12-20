package tests

import (
	"os"
	"strings"
	"testing"
)

func TestVerifiedInstallerGuide_REQ_007(t *testing.T) {
	doc, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	guide := strings.ReplaceAll(string(doc), "\r\n", "\n")
	_, install, ok := strings.Cut(guide, "## インストールと認証\n")
	if !ok {
		t.Fatal("missing installation guide")
	}
	quick, rest, ok := strings.Cut(install, "### 検証付きインストール\n")
	if !ok {
		t.Fatal("missing separate verified installation instructions")
	}
	for _, example := range []string{
		"### クイックインストール",
		"スクリプトを直接実行",
		"irm https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/main/install.ps1 | iex\n",
		"curl -fsSL https://raw.githubusercontent.com/yuma-shin/rokadoc-cli/main/install.sh | sh\n",
	} {
		if !strings.Contains(quick, example) {
			t.Errorf("missing quick installation instruction: %s", example)
		}
	}
	verified, _, _ := strings.Cut(rest, "\n### ")
	for _, unsafe := range []string{"/main/install.", "| iex", "| sh\n"} {
		if strings.Contains(verified, unsafe) {
			t.Errorf("unverified installer invocation: %s", unsafe)
		}
	}
	for _, check := range []string{"Get-FileHash", "sha256sum", "/$tag/install.ps1", "/$tag/install.sh", "ROKADOC_VERSION", "SHA-256 mismatch"} {
		if !strings.Contains(verified, check) {
			t.Errorf("missing %s in installer guide", check)
		}
	}
	workflow, err := os.ReadFile("../.github/workflows/publish.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(workflow), "sha256sum install.ps1 install.sh") || !strings.Contains(string(workflow), "GITHUB_STEP_SUMMARY") {
		t.Error("missing installer digests in release summary")
	}
}
