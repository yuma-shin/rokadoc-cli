package main

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

type spaceLocation string

const (
	spaceQuery  spaceLocation = "query"
	spaceForm   spaceLocation = "form"
	spaceHeader spaceLocation = "header"
	spacePath   spaceLocation = "path"
)

type endpoint struct {
	command, summary, method, path string
	space                          spaceLocation
	multipart                      bool
	required                       []string
	accept                         string
	download                       bool
}

func (e endpoint) timeout() time.Duration {
	if e.multipart {
		return 10 * time.Minute
	}
	return 2 * time.Minute
}

func (e endpoint) description() string {
	description := fmt.Sprintf("%s\n%s %s", e.summary, e.method, e.path)
	var required []string
	if e.space == spacePath {
		required = append(required, "--space-id ID or --space-name NAME")
	}
	for _, name := range e.required {
		switch {
		case name == "upload_file":
			required = append(required, "--file upload_file=PATH")
		case name == "encoded_flow":
			required = append(required, "--flow-json PATH or --form encoded_flow=B64")
		case e.multipart:
			required = append(required, "--form "+name+"=VALUE or --form-file "+name+"=PATH")
		default:
			required = append(required, "--query "+name+"=VALUE or --query-file "+name+"=PATH")
		}
	}
	if e.download {
		required = append(required, "--output PATH or --output -")
	}
	if len(required) > 0 {
		description += "\n\nRequired:\n  " + strings.Join(required, "\n  ")
	}
	return description
}

const (
	jsonType   = "application/json"
	eventType  = "text/event-stream"
	spacesPath = "/v1/user/spaces/join"
	conversion = "/v1/user/conversions"
	chatlog    = "/v1/user/chatlog"
	knowledge  = "/v1/api/knowledge"
)

var endpoints = []endpoint{
	{command: "spaces list", summary: "List accessible spaces", method: http.MethodGet, path: spacesPath},
	{command: "conversion create", summary: "Upload a document for conversion", method: http.MethodPost, path: "/v1/api/conversions", space: spaceForm, multipart: true, required: []string{"upload_file"}},
	{command: "conversion list", summary: "List conversion jobs", method: http.MethodGet, path: conversion, space: spaceQuery},
	{command: "conversion status", summary: "Get a conversion job's status", method: http.MethodGet, path: conversion + "/{conversion_id}/status", space: spaceQuery},
	{command: "conversion document", summary: "Get a converted document", method: http.MethodGet, path: conversion + "/{conversion_id}/document", space: spaceQuery},
	{command: "conversion pdf", summary: "Download the original PDF", method: http.MethodGet, path: conversion + "/{conversion_id}/downloadpdf", space: spaceQuery, accept: "application/pdf", download: true},
	{command: "conversion jpeg", summary: "Download a page or element image", method: http.MethodGet, path: conversion + "/{conversion_id}/part/jpeg", space: spaceQuery, accept: "image/jpeg", download: true},
	{command: "conversion delete", summary: "Delete a conversion job", method: http.MethodDelete, path: conversion + "/{conversion_id}"},
	{command: "tag list", summary: "Get a conversion job's tags", method: http.MethodGet, path: conversion + "/{conversion_id}/tags", space: spaceQuery},
	{command: "tag add", summary: "Add a tag to a conversion job", method: http.MethodPost, path: conversion + "/{conversion_id}/tags", space: spaceForm, multipart: true, required: []string{"tag_name"}},
	{command: "tag delete", summary: "Remove a tag from a conversion job", method: http.MethodDelete, path: conversion + "/{conversion_id}/tags", space: spaceForm, multipart: true, required: []string{"tag_name"}},
	{command: "storage usage", summary: "Get storage usage and quota", method: http.MethodGet, path: "/v1/user/storage/usage", space: spaceQuery},
	{command: "search query", summary: "Search converted documents", method: http.MethodGet, path: "/v1/api/search", space: spaceQuery, required: []string{"message"}},
	{command: "search rag", summary: "Send a message to RAG", method: http.MethodPost, path: "/v1/api/rag", space: spaceForm, multipart: true, required: []string{"message"}},
	{command: "chat list", summary: "List chat logs", method: http.MethodGet, path: chatlog, space: spaceQuery},
	{command: "chat get", summary: "Get a chat log and its messages", method: http.MethodGet, path: chatlog + "/{chatlog_id}", space: spaceQuery},
	{command: "chat update", summary: "Update a chat log's title", method: http.MethodPut, path: chatlog + "/{chatlog_id}", space: spaceForm, multipart: true},
	{command: "chat feedback", summary: "Submit feedback on a message", method: http.MethodPut, path: chatlog + "/message/{message_id}", multipart: true},
	{command: "knowledge list", summary: "List knowledge entries", method: http.MethodGet, path: "/v1/user/knowledge", space: spaceQuery},
	{command: "knowledge create", summary: "Create a knowledge entry", method: http.MethodPost, path: knowledge, space: spaceForm, multipart: true, required: []string{"title", "content"}},
	{command: "knowledge update", summary: "Replace a knowledge entry's title and content", method: http.MethodPut, path: knowledge + "/{knowledge_id}", space: spaceForm, multipart: true, required: []string{"title", "content"}},
	{command: "knowledge delete", summary: "Delete a knowledge entry", method: http.MethodDelete, path: knowledge + "/{knowledge_id}", space: spaceHeader},
	{command: "workflow list", summary: "List the user's workflow presets", method: http.MethodGet, path: "/v1/user/agent-workflow-presets"},
	{command: "workflow list-space", summary: "List shared workflow presets", method: http.MethodGet, path: "/v1/space/{space_id}/agent-workflow-presets", space: spacePath},
	{command: "workflow get", summary: "Get a workflow preset", method: http.MethodGet, path: "/v1/api/agent-workflow-presets/{preset_id}"},
	{command: "workflow run", summary: "Run an Agent Flow and stream its events", method: http.MethodPost, path: "/v1/api/agentflow", space: spaceForm, multipart: true, required: []string{"encoded_flow"}, accept: eventType},
	{command: "workflow attachment", summary: "Download an Agent Flow attachment", method: http.MethodGet, path: "/v1/api/agentflow/message/{message_id}/attachments/{attachment_id}", space: spaceQuery, accept: "*/*", download: true},
	{command: "workflow export", summary: "Download a report or slide export", method: http.MethodGet, path: "/v1/api/artifacts/{artifact_id}/revisions/{revision_no}/exports/{name}", space: spaceQuery, accept: "*/*", download: true},
}
