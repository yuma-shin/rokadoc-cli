package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fieldKind int

const (
	stringField fieldKind = iota
	integerField
	numberField
	booleanField
	listField // array of strings, sent as a repeated API field
	fileField // absolute path on the computer that runs the server
	flowField // JSON object, sent as Base64
)

type fieldLocation int

const (
	inRequest fieldLocation = iota // resolved to inQuery or inForm by toolFields
	inQuery
	inForm
	inPath
	inSpaceID
	inSpaceName
	inOutput
	inOffset
)

type toolField struct {
	name, description string
	kind              fieldKind
	where             fieldLocation
	required          bool
	choices           []string
}

var (
	searchFields = []toolField{
		{name: "message", description: "search text or question"},
		{name: "search_top_k", kind: integerField, description: "number of chunks to retrieve, 3 by default and 5 at most"},
		{name: "tags_filter", kind: listField, description: "tag names to filter by"},
		{name: "tags_filter_include", kind: booleanField, description: "true (default) keeps items with the tags, false excludes them"},
		{name: "adjacent_chunks", kind: integerField, description: "pages to include before and after each match, 0 by default"},
	}
	presetFields = []toolField{
		{name: "kind", choices: []string{"agent", "workflow", "skill"}, description: "return only this kind, all by default"},
	}
	tagFields       = []toolField{{name: "tag_name", description: "tag name"}}
	knowledgeFields = []toolField{
		{name: "title", description: "title"},
		{name: "content", description: "body text"},
	}
	spaceAdmin = toolField{name: "space_admin", kind: booleanField, description: "true to read other users' chats as a space administrator"}
)

// toolRequestFields lists the fields that the API reference documents for each command.
// https://docs.rokadoc.ntt.com/docs/api/
var toolRequestFields = map[string][]toolField{
	"conversion create": {
		{name: "upload_file", kind: fileField, description: "PDF, Word, PowerPoint, Excel or image file to convert"},
		{name: "folder_id", description: "destination folder ID, the root by default"},
		{name: "from_page", kind: integerField, description: "first page, starting at 1"},
		{name: "to_page", kind: integerField, description: "last page"},
		{name: "is_overwrite", kind: booleanField, description: "true deletes existing jobs for a file of the same name; false (default) numbers the new name"},
		{name: "vllm_prompt", description: "prompt for describing images in the document"},
		{name: "vllm_name", description: "model for describing images; the string null turns descriptions off"},
		{name: "layout_algo_names", kind: listField, choices: []string{"cloud_layout_all", "miner_layout_text_line", "com_layout_only", "com_layout_text_line"}, description: "layout analysis tools"},
		{name: "image_tag", kind: booleanField, description: "true outputs images as tags"},
		{name: "contextual_retrieval", kind: booleanField, description: "true adds surrounding context to each chunk"},
		{name: "knowledge_ids", kind: listField, description: "knowledge entry IDs that inform image descriptions"},
	},
	"conversion list": {
		{name: "page", kind: integerField, description: "page number, starting at 1"},
		{name: "page_size", kind: integerField, description: "items per page, 20 by default"},
		{name: "search_title", description: "text to find in titles"},
		{name: "tags_filter", kind: listField, description: "tag names to filter by"},
		{name: "tags_filter_include", kind: booleanField, description: "true (default) keeps jobs with the tags, false excludes them"},
		{name: "status_filter", kind: listField, choices: []string{"Pending", "Running", "Succeeded", "Failed", "Retrying"}, description: "statuses to return"},
		{name: "include_tags", kind: booleanField, description: "true adds each job's tags"},
		{name: "sort", choices: []string{"newest", "name_asc", "name_desc"}, description: "sort order, newest by default"},
	},
	"conversion jpeg": {
		{name: "page_number", kind: integerField, description: "page number, 1 by default"},
		{name: "reading_order", kind: integerField, description: "element on the page to crop, the whole page by default"},
	},
	"tag add":      tagFields,
	"tag delete":   tagFields,
	"search query": searchFields,
	"search rag": append(slices.Clone(searchFields),
		toolField{name: "chatlog_id", description: "chat to continue, a new chat by default"},
		toolField{name: "search_on", kind: booleanField, description: "false asks the language model without searching documents"},
		toolField{name: "use_llm", description: "language model, chosen by rokadoc by default"},
		toolField{name: "reasoning_effort", choices: []string{"none", "low", "medium", "high", "xhigh"}, description: "reasoning strength, medium by default"},
		toolField{name: "system_prompt", description: "system prompt for the answer"},
		toolField{name: "retrieval_query_generation_system_prompt", description: "system prompt for generating the search query"},
		toolField{name: "highlight_display", kind: booleanField, description: "true returns the positions of matching elements"},
		toolField{name: "temperature", kind: numberField, description: "sampling temperature for models without reasoning"},
		toolField{name: "upload_file", kind: fileField, description: "image or other file to include in the question"},
	),
	"chat list": {
		{name: "limit", kind: integerField, description: "maximum number of chats, 100 by default and 1000 at most"},
		{name: "offset", kind: integerField, description: "number of chats to skip"},
		{name: "q", description: "text to find in titles"},
	},
	"chat get":            {spaceAdmin},
	"chat update":         {{name: "chatlog_title", description: "new title"}},
	"chat feedback":       {{name: "feedback", choices: []string{"good", "bad"}, description: "rating; nothing changes if omitted"}},
	"knowledge create":    knowledgeFields,
	"knowledge update":    knowledgeFields,
	"workflow list":       presetFields,
	"workflow list-space": presetFields,
	"workflow run": {
		{name: "encoded_flow", kind: flowField, description: "object with message plus the agent_nodes and edges from workflow_get; add selected_option_id to answer a choice, or retry"},
		{name: "chatlog_id", description: "chat to continue, required to answer an interrupt event"},
		{name: "upload_file", kind: fileField, description: "image for a multimodal node"},
	},
	"workflow attachment": {spaceAdmin},
}

var toolPathFields = map[string]toolField{
	"conversion_id": {description: "conversion job ID"},
	"chatlog_id":    {description: "chat log ID"},
	"message_id":    {description: "message ID, such as assistant_message_id from search_rag"},
	"knowledge_id":  {description: "knowledge entry ID"},
	"preset_id":     {description: "workflow preset ID"},
	"attachment_id": {description: "attachment ID from chat_get or a workflow event"},
	"artifact_id":   {description: "artifact ID from a workflow event"},
	"revision_no":   {kind: integerField, description: "artifact revision number"},
	"name":          {description: "export file name"},
}

var toolNotes = map[string]string{
	"conversion create":   "Returns a conversion_id; poll conversion_status until it is Succeeded.",
	"conversion document": "roka_response is null until the job has Succeeded.",
	"search query":        "Returns matching passages without generating an answer.",
	"search rag":          "Returns an answer with its sources and saves the exchange in the chat history. Prefer search_query to read passages yourself.",
	"knowledge update":    "Both fields are replaced; pass the current value to keep one.",
	"workflow run":        "A workflow can write records or send data to external services. The final_output event holds the answer. After an interrupt event, ask the user and call again with the same chatlog_id.",
}

func toolName(command string) string {
	return strings.NewReplacer(" ", "_", "-", "_").Replace(command)
}

func toolDescription(e endpoint) string {
	description := e.summary + "."
	if note := toolNotes[e.command]; note != "" {
		description += " " + note
	}
	return description
}

// toolHints lets clients choose when to ask the user. Downloads create a local
// file, and conversion create can overwrite, so neither counts as harmless.
func toolHints(e endpoint) mcp.ToolAnnotations {
	destructive := e.method == http.MethodDelete || e.method == http.MethodPut || e.accept == eventType || e.command == "conversion create"
	return mcp.ToolAnnotations{ReadOnlyHint: e.method == http.MethodGet && !e.download, DestructiveHint: &destructive}
}

func toolFields(e endpoint) []toolField {
	var fields []toolField
	for _, segment := range strings.Split(e.path, "/") {
		if name, ok := pathParameter(segment); ok && name != "space_id" {
			field := toolPathFields[name]
			field.name, field.where, field.required = name, inPath, true
			fields = append(fields, field)
		}
	}
	for _, field := range toolRequestFields[e.command] {
		field.required = slices.Contains(e.required, field.name)
		field.where = inQuery
		if e.multipart {
			field.where = inForm
		}
		if field.kind == flowField {
			field.name = "flow"
		}
		fields = append(fields, field)
	}
	if e.space != "" {
		note := "omit both for the default space"
		if e.space == spacePath {
			note = "one of the two is required"
		}
		fields = append(fields,
			toolField{name: "space_id", where: inSpaceID, required: e.space == spacePath, description: "space ID, instead of space_name; " + note},
			toolField{name: "space_name", where: inSpaceName, description: "exact space name, instead of space_id"})
	}
	switch {
	case e.download:
		fields = append(fields, toolField{name: "output_path", kind: fileField, where: inOutput, required: true, description: "new file to create; existing files are never overwritten"})
	case e.method == http.MethodGet:
		fields = append(fields, toolField{name: "response_offset", kind: integerField, where: inOffset, description: "byte position to continue a truncated response from"})
	}
	return fields
}

func toolSchema(fields []toolField) map[string]any {
	properties := make(map[string]any)
	required := []string{}
	for _, field := range fields {
		property := map[string]any{"type": field.kind.jsonType(), "description": field.description}
		if field.kind == fileField {
			property["description"] = "absolute path on the user's computer: " + field.description
		}
		value := property
		if field.kind == listField {
			value = map[string]any{"type": "string"}
			property["items"] = value
		}
		if len(field.choices) > 0 {
			value["enum"] = field.choices
		}
		properties[field.name] = property
		if field.required && field.where != inSpaceID {
			required = append(required, field.name)
		}
	}
	return map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
}

func (k fieldKind) jsonType() string {
	switch k {
	case integerField:
		return "integer"
	case numberField:
		return "number"
	case booleanField:
		return "boolean"
	case listField:
		return "array"
	case flowField:
		return "object"
	default:
		return "string"
	}
}

func (f toolField) apiName() string {
	if f.kind == flowField {
		return "encoded_flow"
	}
	return f.name
}

// decode converts a JSON value to the text sent to the API. It rejects null,
// which encoding/json would silently accept as an empty value.
func (f toolField) decode(raw json.RawMessage) ([]string, error) {
	invalid := fmt.Errorf("%s must be of type %s", f.name, f.kind.jsonType())
	if string(raw) == "null" {
		return nil, invalid
	}
	var values []string
	switch f.kind {
	case integerField, numberField:
		var number float64
		if json.Unmarshal(raw, &number) != nil {
			return nil, invalid
		}
		text := string(raw)
		if f.kind == integerField {
			if number != math.Trunc(number) || math.Abs(number) > 1<<53 {
				return nil, invalid
			}
			text = strconv.FormatInt(int64(number), 10)
		}
		values = []string{text}
	case booleanField:
		var value bool
		if json.Unmarshal(raw, &value) != nil {
			return nil, invalid
		}
		values = []string{strconv.FormatBool(value)}
	case listField:
		var items []*string
		if json.Unmarshal(raw, &items) != nil || slices.Contains(items, nil) {
			return nil, fmt.Errorf("%s must be an array of strings", f.name)
		}
		for _, item := range items {
			values = append(values, *item)
		}
	case flowField:
		if !isJSONObject(raw) {
			return nil, invalid
		}
		return []string{base64.StdEncoding.EncodeToString(raw)}, nil
	default:
		var value string
		if json.Unmarshal(raw, &value) != nil {
			return nil, invalid
		}
		if f.kind == fileField && !filepath.IsAbs(value) {
			return nil, fmt.Errorf("%s must be an absolute path on the user's computer", f.name)
		}
		values = []string{value}
	}
	for _, value := range values {
		if len(f.choices) > 0 && !slices.Contains(f.choices, value) {
			return nil, fmt.Errorf("%s must be one of: %s", f.name, strings.Join(f.choices, ", "))
		}
	}
	return values, nil
}
