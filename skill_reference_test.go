package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type skillCommandRow struct {
	description string
	space       string
	multipart   string
	required    string
}

func TestSkillCommandReferenceMatchesCLI(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("plugins", "rokadoc", "skills", "rokadoc", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}

	rows := parseSkillCommandTable(t, string(data))

	builtins := map[string]string{
		"auth login":  "Save the API key and Base URL in the OS keyring",
		"auth status": "Check for saved credentials",
		"auth logout": "Remove saved credentials",
		"spaces id":   "Resolve an exact space name to its ID",
		"version":     "Print the CLI version",
	}
	expected := make(map[string]bool, len(builtins)+len(endpoints))
	for name, summary := range builtins {
		expected[name] = true
		row, ok := rows[name]
		if !ok {
			t.Errorf("SKILL.md command reference is missing built-in command %q", name)
			continue
		}
		if row.description != summary {
			t.Errorf("command %q description = %q, want %q", name, row.description, summary)
		}
	}

	for _, e := range endpoints {
		expected[e.command] = true
		row, ok := rows[e.command]
		if !ok {
			t.Errorf("SKILL.md command reference is missing endpoint %q", e.command)
			continue
		}
		if row.description != e.summary {
			t.Errorf("command %q description = %q, want %q", e.command, row.description, e.summary)
		}

		wantSpace := "-"
		if e.space == spacePath {
			wantSpace = "required"
		} else if e.space != "" {
			wantSpace = "optional"
		}
		if row.space != wantSpace {
			t.Errorf("command %q space = %q, want %q", e.command, row.space, wantSpace)
		}

		wantMultipart := "no"
		if e.multipart {
			wantMultipart = "yes"
		}
		if row.multipart != wantMultipart {
			t.Errorf("command %q multipart = %q, want %q", e.command, row.multipart, wantMultipart)
		}

		for _, segment := range strings.Split(e.path, "/") {
			name, ok := pathParameter(segment)
			if !ok {
				continue
			}
			if name == "space_id" {
				if !strings.Contains(row.required, "--space-id") || !strings.Contains(row.required, "--space-name") {
					t.Errorf("command %q required column %q must mention --space-id and --space-name", e.command, row.required)
				}
				continue
			}
			flagName := "--" + strings.ReplaceAll(name, "_", "-")
			if !strings.Contains(row.required, flagName) {
				t.Errorf("command %q required column %q is missing path flag %q", e.command, row.required, flagName)
			}
		}

		if e.download && !strings.Contains(row.required, "--output") {
			t.Errorf("download command %q required column %q must mention --output", e.command, row.required)
		}
		if e.accept == eventType && !strings.Contains(row.required, "--flow-json") {
			t.Errorf("Agent Flow command %q required column %q must mention --flow-json", e.command, row.required)
		}
		for _, req := range e.required {
			if !strings.Contains(row.required, req) {
				t.Errorf("command %q required column %q is missing required parameter %q", e.command, row.required, req)
			}
		}
	}

	for name := range rows {
		if !expected[name] {
			t.Errorf("SKILL.md command reference contains unknown command %q", name)
		}
	}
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
