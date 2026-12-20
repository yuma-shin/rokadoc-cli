package main

import (
	"context"
	"net/url"
	"regexp"
	"strings"
)

type inputKind int

const (
	literal inputKind = iota
	textFile
	uploadFile
)

type parameter struct {
	name, value string
	kind        inputKind
}

type parameters []parameter

var parameterName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func (p *parameters) add(kind inputKind) func(string) error {
	return func(arg string) error {
		name, value, ok := strings.Cut(arg, "=")
		if !ok || !parameterName.MatchString(name) {
			return usageError("expected KEY=VALUE")
		}
		*p = append(*p, parameter{name: name, value: value, kind: kind})
		return nil
	}
}

func (p parameters) has(name string, upload bool) bool {
	for _, field := range p {
		if field.name == name && (field.kind == uploadFile) == upload {
			return true
		}
	}
	return false
}

func (p parameters) values() url.Values {
	values := make(url.Values)
	for _, field := range p {
		values.Add(field.name, field.value)
	}
	return values
}

func (p *parameter) readText(ctx context.Context, limit int) error {
	if p.kind != textFile {
		return nil
	}
	data, err := readInput(ctx, p.value, limit)
	if err != nil {
		return err
	}
	p.value = string(data)
	p.kind = literal
	return nil
}

// Generic API fields must select the same location as the endpoint's space flag.
// Read file-backed IDs once so the validated value is the one we send.
func (o *requestOptions) prepareSpace(ctx context.Context, location spaceLocation) error {
	selected := o.spaceID != "" || o.spaceName != ""
	if o.spaceID != "" && !validPathValue(o.spaceID) {
		return usageError("invalid --space-id")
	}
	if location == spacePath && !selected {
		return usageError("specify --space-id or --space-name")
	}
	for _, group := range []struct {
		where  spaceLocation
		fields parameters
	}{{spaceQuery, o.query}, {spaceForm, o.form}} {
		for i := range group.fields {
			field := &group.fields[i]
			if field.name != "space_id" {
				continue
			}
			if selected || location != group.where || field.kind == uploadFile {
				return usageError("use a single --space-id or --space-name and remove other space_id fields")
			}
			if err := field.readText(ctx, maxInputSize); err != nil {
				return err
			}
			if !validPathValue(field.value) {
				return usageError("invalid space_id")
			}
			selected = true
		}
	}
	return nil
}

const queryTooLarge = usageError("the complete URL-encoded query is limited to 16 MiB")

// Match url.QueryEscape byte lengths without allocating the expanded string.
// Parameter names already consist solely of URL-safe ASCII.
func encodedValueSize(value string) int {
	size := len(value)
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == ' ' || c == '-' || c == '_' || c == '.' || c == '~' {
			continue
		}
		size += 2
	}
	return size
}

func (p parameters) prepareQuery(ctx context.Context) error {
	remaining := maxInputSize
	for i := range p {
		if err := ctx.Err(); err != nil {
			return networkError(err)
		}
		field := &p[i]
		remaining -= len(field.name) + 1 // '='
		if i > 0 {
			remaining-- // '&'
		}
		if remaining < 0 {
			return queryTooLarge
		}
		if err := field.readText(ctx, remaining); err != nil {
			return err
		}
		remaining -= encodedValueSize(field.value)
		if remaining < 0 {
			return queryTooLarge
		}
	}
	return nil
}
