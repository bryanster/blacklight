package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

const (
	componentPrefix = "#/components/schemas/"
	defsPrefix      = "#/$defs/"
)

// schemas turns the document's schemas into self-contained JSON Schema. An
// OpenAPI 3.1 schema already is JSON Schema 2020-12, so the work is only in
// making the references resolve inside the tool rather than inside a document
// the client does not have.
type schemas struct {
	components openapi3.Schemas
}

// convert renders one schema, adding to defs everything it refers to.
func (s schemas) convert(ref *openapi3.SchemaRef, defs map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(ref)
	if err != nil {
		return nil, fmt.Errorf("render a schema: %w", err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("read back a schema: %w", err)
	}
	if err := s.localise(schema, defs); err != nil {
		return nil, err
	}
	return schema, nil
}

// localise rewrites a schema in place: references point at defs, and the
// keywords only OpenAPI gives a meaning to are dropped.
func (s schemas) localise(schema, defs map[string]any) error {
	for key, value := range schema {
		switch {
		case key == "$ref":
			if err := s.localiseRef(schema, value, defs); err != nil {
				return err
			}
		case key == "example", key == "examples", key == "discriminator",
			key == "xml", key == "externalDocs", strings.HasPrefix(key, "x-"):
			delete(schema, key)
		case key == "default", key == "const", key == "enum", key == "required":
			// Values, not schemas: whatever is in there is meant literally.
		case key == "properties", key == "patternProperties":
			// Names to schemas, so a property called "example" is kept.
			named, ok := value.(map[string]any)
			if !ok {
				return fmt.Errorf("%s is a %T, want an object", key, value)
			}
			for _, property := range named {
				if err := s.localiseAny(property, defs); err != nil {
					return err
				}
			}
		default:
			if err := s.localiseAny(value, defs); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s schemas) localiseAny(value any, defs map[string]any) error {
	switch value := value.(type) {
	case map[string]any:
		return s.localise(value, defs)
	case []any:
		for _, item := range value {
			if err := s.localiseAny(item, defs); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s schemas) localiseRef(schema map[string]any, value any, defs map[string]any) error {
	target, ok := value.(string)
	name, isComponent := strings.CutPrefix(target, componentPrefix)
	if !ok || !isComponent {
		return fmt.Errorf("reference %v is not to %s…", value, componentPrefix)
	}
	schema["$ref"] = defsPrefix + name
	if _, done := defs[name]; done {
		return nil
	}
	component := s.components[name]
	if component == nil {
		return fmt.Errorf("reference to %s, which the document does not define", name)
	}
	// Claimed before it is converted, so that a recursive schema terminates.
	defs[name] = nil
	converted, err := s.convert(component, defs)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	defs[name] = converted
	return nil
}
