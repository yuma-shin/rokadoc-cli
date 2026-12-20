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
	for _, unsafe := range []string{"/main/install.", "| iex", "| sh\n"} {
		if strings.Contains(guide, unsafe) {
			t.Errorf("unverified installer invocation: %s", unsafe)
		}
	}
	for _, check := range []string{"Get-FileHash", "sha256sum", "install.ps1", "install.sh", "ROKADOC_VERSION"} {
		if !strings.Contains(string(doc), check) {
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
