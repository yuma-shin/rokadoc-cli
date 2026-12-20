package tests

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type skillCommandRow struct {
	description string
	space       string
	multipart   string
	required    string
}

func TestSkillCommandReferenceMatchesCLI_REQ_005(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	binary := filepath.Join(t.TempDir(), binaryName())
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "..")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, output)
	}

	data, err := os.ReadFile(filepath.Join("..", "plugins", "rokadoc", "skills", "rokadoc", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	rows := parseSkillCommandTable(t, string(data))

	helpOut := runCLIHelp(t, binary, "--help")
	cliCommands := parseHelpCommands(t, helpOut)

	for name, summary := range cliCommands {
		row, ok := rows[name]
		if !ok {
			t.Errorf("SKILL.md command reference is missing command %q", name)
			continue
		}
		if row.description != summary {
			t.Errorf("command %q description = %q, want %q", name, row.description, summary)
		}
		if name == "version" {
			continue
		}

		fields := strings.Fields(name)
		subHelp := runCLIHelp(t, binary, append(fields, "--help")...)

		wantSpace := "-"
		switch {
		case strings.Contains(subHelp, "{space_id}"):
			wantSpace = "required"
			if !strings.Contains(row.required, "--space-id") || !strings.Contains(row.required, "--space-name") {
				t.Errorf("command %q required column %q must mention --space-id and --space-name", name, row.required)
			}
		case strings.Contains(subHelp, "-space-id "):
			wantSpace = "optional"
		}
		if row.space != wantSpace {
			t.Errorf("command %q space = %q, want %q", name, row.space, wantSpace)
		}

		wantMultipart := "no"
		if strings.Contains(subHelp, "-form ") {
			wantMultipart = "yes"
		}
		if row.multipart != wantMultipart {
			t.Errorf("command %q multipart = %q, want %q", name, row.multipart, wantMultipart)
		}

		for _, line := range strings.Split(subHelp, "\n") {
			if _, param, ok := strings.Cut(line, "required path parameter "); ok {
				flagName := "--" + strings.ReplaceAll(strings.TrimSpace(param), "_", "-")
				if !strings.Contains(row.required, flagName) {
					t.Errorf("command %q required column %q is missing path flag %q", name, row.required, flagName)
				}
			}
		}
		if strings.Contains(subHelp, "required exact space name") && !strings.Contains(row.required, "--name") {
			t.Errorf("command %q required column %q must mention --name", name, row.required)
		}
		if strings.Contains(subHelp, "-flow-json ") && !strings.Contains(row.required, "--flow-json") {
			t.Errorf("command %q required column %q must mention --flow-json", name, row.required)
		}
	}

	for name := range rows {
		if _, ok := cliCommands[name]; !ok {
			t.Errorf("SKILL.md command reference contains unknown command %q", name)
		}
	}
}

func runCLIHelp(t *testing.T, binary string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("rokadoc-cli %v failed: %v\nstdout: %s\nstderr: %s", args, err, stdout.String(), stderr.String())
	}
	return stdout.String()
}

func parseHelpCommands(t *testing.T, content string) map[string]string {
	t.Helper()
	commands := make(map[string]string)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimRight(line, "\r")
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		name, summary, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if !ok {
			t.Fatalf("unexpected --help command line: %q", line)
		}
		commands[strings.TrimSpace(name)] = strings.TrimSpace(summary)
	}
	if len(commands) == 0 {
		t.Fatal("parsed zero commands from rokadoc-cli --help")
	}
	return commands
}

func parseSkillCommandTable(t *testing.T, content string) map[string]skillCommandRow {
	t.Helper()
	_, section, ok := strings.Cut(content, "## Command Reference")
	if !ok {
		t.Fatal("SKILL.md is missing ## Command Reference section")
	}

	rows := make(map[string]skillCommandRow)
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		parts := strings.Split(strings.Trim(line, "|"), "|")
		if len(parts) != 5 {
			t.Fatalf("unexpected command table row format: %q", line)
		}
		command := strings.Trim(strings.TrimSpace(parts[0]), "`")
		if _, dup := rows[command]; dup {
			t.Fatalf("duplicate command in SKILL.md table: %q", command)
		}
		rows[command] = skillCommandRow{
			description: strings.TrimSpace(parts[1]),
			space:       strings.TrimSpace(parts[2]),
			multipart:   strings.TrimSpace(parts[3]),
			required:    strings.TrimSpace(parts[4]),
		}
	}
	return rows
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "rokadoc-cli.exe"
	}
	return "rokadoc-cli"
}
