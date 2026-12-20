package tests

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRequiredFields_REQ_005(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), binaryName())
	if data, err := exec.CommandContext(ctx, "go", "build", "-o", binary, "..").CombinedOutput(); err != nil {
		t.Fatalf("building CLI: %v\n%s", err, data)
	}
	data, err := os.ReadFile("../plugins/rokadoc/skills/rokadoc/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	// Compare API field names independently of example values and path flags.
	pattern := regexp.MustCompile(`--(?:form |file |query )[A-Za-z0-9_-]+=|--output PATH`)
	for name, row := range parseSkillCommandTable(t, string(data)) {
		help := runCLIHelp(t, binary, append(strings.Fields(name), "--help")...)
		_, section, _ := strings.Cut(help, "Required:\n")
		required, _, _ := strings.Cut(section, "\n\n")
		got := pattern.FindAllString(required, -1)
		want := pattern.FindAllString(row.required, -1)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: help requires %v, Skill lists %v", name, got, want)
		}
	}
}
