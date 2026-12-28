package mcp

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Argument accessors over the decoded arguments object. Numbers
// arrive as json.Number (UseNumber) so integers stay exact.
// validateArgs has already checked types against the tool schema
// before a handler runs; these helpers only extract.

func argString(args map[string]interface{}, name string) string {
	value, _ := args[name].(string)
	return value
}

func argBool(args map[string]interface{}, name string) bool {
	value, _ := args[name].(bool)
	return value
}

func argInt(args map[string]interface{}, name string, fallback int) int {
	if number, ok := args[name].(json.Number); ok {
		if value, err := number.Int64(); err == nil {
			return int(value)
		}
	}
	return fallback
}

func argStrings(args map[string]interface{}, name string) []string {
	raw, _ := args[name].([]interface{})
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func argPresent(args map[string]interface{}, name string) bool {
	_, ok := args[name]
	return ok
}

// validateArgs checks arguments against the tool's inputSchema:
// required fields, no unknown fields, primitive types, enums and
// numeric/length bounds. It implements the subset of JSON Schema
// the catalog uses, deliberately: a general validator dependency
// would enter both lines for schemas this server authors itself.
func validateArgs(tool *toolDef, args map[string]interface{}) error {
	schema := tool.inputSchema
	properties, _ := schema["properties"].(map[string]interface{})
	for name := range args {
		if _, ok := properties[name]; !ok {
			known := make([]string, 0, len(properties))
			for key := range properties {
				known = append(known, key)
			}
			sort.Strings(known)
			return fmt.Errorf("unknown argument %q for %s (valid: %s)", name, tool.Name, strings.Join(known, ", "))
		}
	}
	if required, ok := schema["required"].([]string); ok {
		for _, name := range required {
			if _, present := args[name]; !present {
				return fmt.Errorf("%s requires argument %q", tool.Name, name)
			}
		}
	}
	names := make([]string, 0, len(args))
	for name := range args {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		prop, _ := properties[name].(map[string]interface{})
		if err := validateValue(name, prop, args[name]); err != nil {
			return err
		}
	}
	return nil
}

func validateValue(name string, schema map[string]interface{}, value interface{}) error {
	if schema == nil {
		return nil
	}
	if enum, ok := schema["enum"].([]string); ok {
		text, _ := value.(string)
		for _, allowed := range enum {
			if text == allowed {
				return nil
			}
		}
		return fmt.Errorf("argument %q must be one of: %s", name, strings.Join(enum, ", "))
	}
	switch schema["type"] {
	case "string":
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("argument %q must be a string", name)
		}
		if min, ok := schema["minLength"].(int); ok && len(text) < min {
			return fmt.Errorf("argument %q must be at least %d characters", name, min)
		}
		if max, ok := schema["maxLength"].(int); ok && len(text) > max {
			return fmt.Errorf("argument %q must be at most %d characters", name, max)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("argument %q must be a boolean", name)
		}
	case "integer":
		number, ok := value.(json.Number)
		if !ok {
			return fmt.Errorf("argument %q must be an integer", name)
		}
		parsed, err := number.Int64()
		if err != nil {
			return fmt.Errorf("argument %q must be an integer", name)
		}
		if min, ok := schema["minimum"].(int); ok && parsed < int64(min) {
			return fmt.Errorf("argument %q must be at least %d", name, min)
		}
		if max, ok := schema["maximum"].(int); ok && parsed > int64(max) {
			return fmt.Errorf("argument %q must be at most %d", name, max)
		}
	case "array":
		items, ok := value.([]interface{})
		if !ok {
			return fmt.Errorf("argument %q must be an array", name)
		}
		if itemSchema, ok := schema["items"].(map[string]interface{}); ok {
			for _, item := range items {
				if err := validateValue(name, itemSchema, item); err != nil {
					return err
				}
			}
		}
	case "object":
		if _, ok := value.(map[string]interface{}); !ok {
			return fmt.Errorf("argument %q must be an object", name)
		}
	}
	return nil
}

// schema builders keep the catalog readable.

func objectSchema(properties map[string]interface{}, required ...string) map[string]interface{} {
	schema := map[string]interface{}{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringProp(description string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": description}
}

func enumProp(description string, values ...string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": description, "enum": values}
}

func boolProp(description string) map[string]interface{} {
	return map[string]interface{}{"type": "boolean", "description": description}
}

func intProp(description string, minimum, maximum int) map[string]interface{} {
	return map[string]interface{}{
		"type": "integer", "description": description,
		"minimum": minimum, "maximum": maximum,
	}
}

func stringArrayProp(description string, values ...string) map[string]interface{} {
	items := map[string]interface{}{"type": "string"}
	if len(values) > 0 {
		items["enum"] = values
	}
	return map[string]interface{}{
		"type": "array", "description": description, "items": items,
	}
}
