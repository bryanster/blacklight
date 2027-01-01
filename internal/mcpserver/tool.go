package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/bryanster/blacklight/api"
	"github.com/bryanster/blacklight/internal/authz"
)

// bodyArgument is the tool argument carrying an operation's request body. The
// body keeps an argument of its own rather than being spread among the
// parameters, so the two can never claim the same name.
const bodyArgument = "body"

const jsonMediaType = "application/json"

// tool is one operation, ready to be called.
type tool struct {
	definition *mcp.Tool

	// scope is the service-token scope the operation's rule requires, and is
	// empty for an operation that requires only a caller.
	scope authz.TokenScope
	// engagementScoped is whether it acts on something an engagement owns, which
	// is all a token bound to an engagement can reach.
	engagementScoped bool

	method string
	path   string // The document's template, under the base path.
	params []parameter
	// takesBody and needsBody are whether a body is accepted and required.
	takesBody, needsBody bool
}

type parameter struct {
	name     string
	inPath   bool
	required bool
}

// buildTools reads the exposed operations out of the document. Anything it
// cannot represent faithfully is an error, and so a server that does not start:
// the alternative is a tool that is subtly not the operation it is named after.
//
// An exposed operation the document does not have is skipped, because a server
// can be built over another document. TestEveryExposedOperationExists is what
// catches a misspelling.
func buildTools(doc *openapi3.T, basePath string, exposed map[string]effect) (map[string]*tool, error) {
	requirements, err := api.Requirements(doc)
	if err != nil {
		return nil, err
	}
	scopes := make(map[authz.Action]authz.TokenScope)
	for _, rule := range authz.Rules() {
		scopes[rule.Action] = rule.Token
	}

	tools := make(map[string]*tool, len(exposed))
	for _, id := range slices.Sorted(maps.Keys(exposed)) {
		requirement, ok := requirements[id]
		if !ok {
			continue
		}
		item := doc.Paths.Value(requirement.Path)
		built, err := buildTool(doc, item, item.GetOperation(requirement.Method), exposed[id])
		if err != nil {
			return nil, fmt.Errorf("mcpserver: %s: %w", id, err)
		}
		built.method = requirement.Method
		built.path = basePath + requirement.Path
		built.scope = scopes[requirement.Action]
		built.engagementScoped = requirement.Resource.Type.EngagementScoped()
		tools[id] = built
	}
	return tools, nil
}

func buildTool(doc *openapi3.T, item *openapi3.PathItem, op *openapi3.Operation, does effect) (*tool, error) {
	built := &tool{}
	convert := schemas{}
	if doc.Components != nil {
		convert.components = doc.Components.Schemas
	}
	properties, defs := map[string]any{}, map[string]any{}
	required := []string{}

	for _, ref := range slices.Concat(item.Parameters, op.Parameters) {
		param := ref.Value
		if param.In != openapi3.ParameterInPath && param.In != openapi3.ParameterInQuery {
			if param.Required {
				return nil, fmt.Errorf("requires the %s parameter %s, which a tool cannot send", param.In, param.Name)
			}
			continue // The CSRF header, which a token does not need.
		}
		if _, taken := properties[param.Name]; taken || param.Name == bodyArgument {
			return nil, fmt.Errorf("two arguments would be called %s", param.Name)
		}
		if t := param.Schema.Value.Type; t.Includes(openapi3.TypeArray) || t.Includes(openapi3.TypeObject) {
			return nil, fmt.Errorf("the parameter %s is not a single value", param.Name)
		}
		schema, err := convert.convert(param.Schema, defs)
		if err != nil {
			return nil, fmt.Errorf("parameter %s: %w", param.Name, err)
		}
		if param.Description != "" {
			schema["description"] = strings.TrimSpace(param.Description)
		}
		properties[param.Name] = schema
		if param.Required {
			required = append(required, param.Name)
		}
		built.params = append(built.params, parameter{
			name: param.Name, inPath: param.In == openapi3.ParameterInPath, required: param.Required,
		})
	}

	if op.RequestBody != nil {
		media := op.RequestBody.Value.Content[jsonMediaType]
		if media == nil {
			return nil, errors.New("its request body is not JSON")
		}
		schema, err := convert.convert(media.Schema, defs)
		if err != nil {
			return nil, fmt.Errorf("request body: %w", err)
		}
		properties[bodyArgument] = schema
		built.takesBody, built.needsBody = true, op.RequestBody.Value.Required
		if built.needsBody {
			required = append(required, bodyArgument)
		}
	}

	input := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
	}
	if len(defs) > 0 {
		input["$defs"] = defs
	}
	// Rendered once: the SDK would otherwise do it for every tools/list.
	rendered, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("render the input schema: %w", err)
	}

	destructive, openWorld := does == overwrites, false
	built.definition = &mcp.Tool{
		Name:        op.OperationID,
		Title:       strings.TrimSuffix(op.Summary, "."),
		Description: strings.TrimSpace(op.Summary + "\n\n" + op.Description),
		InputSchema: json.RawMessage(rendered),
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    does == reads,
			DestructiveHint: &destructive,
			OpenWorldHint:   &openWorld,
		},
	}
	return built, nil
}

// pathValue is what may be substituted into a path. Every identifier the API
// has is a UUID, an ATT&CK external id or a version number. Being strict is what
// keeps a tool to its own operation: an argument carrying a slash or a dot
// segment could otherwise name a path belonging to a different one, including
// one that is deliberately not exposed.
var pathValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// request builds the API request a call describes. Its errors are written for
// the model that made the call, which is the only one that can correct it.
func (t *tool) request(ctx context.Context, raw json.RawMessage) (*http.Request, error) {
	arguments := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &arguments); err != nil {
			return nil, errors.New("the arguments are not a JSON object")
		}
	}

	path, query := t.path, url.Values{}
	for _, param := range t.params {
		value, present, err := scalar(arguments[param.name])
		delete(arguments, param.name)
		switch {
		case err != nil:
			return nil, fmt.Errorf("%s: %w", param.name, err)
		case !present && param.required:
			return nil, fmt.Errorf("%s is required", param.name)
		case !present:
			continue
		case !param.inPath:
			query.Set(param.name, value)
		case !pathValue.MatchString(value):
			return nil, fmt.Errorf("%s: %q is not an identifier", param.name, value)
		default:
			path = strings.ReplaceAll(path, "{"+param.name+"}", value)
		}
	}

	var body io.Reader = http.NoBody
	hasBody := false
	if t.takesBody {
		content := arguments[bodyArgument]
		delete(arguments, bodyArgument)
		hasBody = len(content) > 0
		if !hasBody && t.needsBody {
			return nil, fmt.Errorf("%s is required", bodyArgument)
		}
		if hasBody {
			body = bytes.NewReader(content)
		}
	}
	if len(arguments) > 0 {
		unknown := strings.Join(slices.Sorted(maps.Keys(arguments)), ", ")
		if t.takesBody {
			return nil, fmt.Errorf("unknown argument(s): %s; request body fields go inside %q", unknown, bodyArgument)
		}
		return nil, fmt.Errorf("unknown argument(s): %s", unknown)
	}

	target := url.URL{Path: path, RawQuery: query.Encode()}
	request, err := http.NewRequestWithContext(ctx, t.method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("build the request: %w", err)
	}
	if hasBody {
		request.Header.Set("Content-Type", jsonMediaType)
	}
	return request, nil
}

// scalar renders a JSON string, number or boolean the way a URL carries it. Null
// is absence, because that is how a model says "no filter".
func scalar(raw json.RawMessage) (value string, present bool, err error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false, nil
	}
	switch raw[0] {
	case '{', '[':
		return "", false, errors.New("want a single value")
	case '"':
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", false, errors.New("want a single value")
		}
		return value, true, nil
	default:
		return string(raw), true, nil
	}
}
