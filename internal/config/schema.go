package config

import "fmt"

// Schema is the version of the profile format this HIDI reads and writes.
// Every profile says it at its top, "schema = 1", so that a later HIDI
// whose format differs can tell the files of this one from its own.
const Schema = 1

// checkSchema reports whether a decoded profile is written for the schema
// of this HIDI, and why not.
func checkSchema(doc map[string]any) error {
	raw, ok := doc["schema"]
	if !ok {
		return fmt.Errorf("missing \"schema\": add \"schema = %d\" at the top of the file", Schema)
	}
	version, ok := raw.(int64)
	if !ok {
		return fmt.Errorf("\"schema\" must be a whole number, not %s", describe(raw))
	}
	switch {
	case version > Schema:
		return fmt.Errorf("the file is written for schema %d, by a newer HIDI; this one reads schema %d: update HIDI to use it", version, Schema)
	case version != Schema:
		return fmt.Errorf("the file is written for schema %d; this HIDI reads schema %d", version, Schema)
	}
	return nil
}

// describe names the TOML type of a decoded value for error messages.
func describe(v any) string {
	switch v.(type) {
	case string:
		return "a string"
	case int64:
		return "a whole number"
	case float64:
		return "a number"
	case bool:
		return "true or false"
	case map[string]any:
		return "a table"
	case []any:
		return "a list"
	}
	return fmt.Sprintf("a value of type %T", v)
}
