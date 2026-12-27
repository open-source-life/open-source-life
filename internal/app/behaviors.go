package app

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/open-source-life/open-source-life/contracts"
	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

var compiledSchemas sync.Map

func compiledSchema(ref string) (*jsonschema.Schema, error) {
	if cached, ok := compiledSchemas.Load(ref); ok {
		return cached.(*jsonschema.Schema), nil
	}
	raw, err := contracts.Schema(ref)
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	var schema any
	if err = json.Unmarshal(raw, &schema); err != nil {
		return nil, err
	}
	if err = compiler.AddResource("urn:osl:"+ref, schema); err != nil {
		return nil, err
	}
	compiled, err := compiler.Compile("urn:osl:" + ref)
	if err != nil {
		return nil, err
	}
	compiledSchemas.Store(ref, compiled)
	return compiled, nil
}

// Authored content is stored in SQLite. The body is literal Markdown; metadata
// lives in typed fields.
func mergeDocument(item *model.Item, p model.Object) error {
	if item.Fields == nil {
		item.Fields = model.Object{}
	}
	if body, ok := p["body"].(string); ok {
		item.Body = body
	}
	if v, ok := p["fields"]; ok {
		fields, ok := v.(map[string]any)
		if !ok {
			return fault("invalid_fields", "fields must be an object")
		}
		for key, value := range fields {
			item.Fields[key] = value
		}
		if item.StreamID == "time_entries" {
			for _, timeKey := range []string{"start_time", "end_time"} {
				if rawTime, ok := item.Fields[timeKey].(string); ok && rawTime != "" {
					if parsed, err := time.Parse(time.RFC3339Nano, rawTime); err == nil {
						item.Fields[timeKey] = parsed.UTC().Format(time.RFC3339Nano)
					}
				} else if rawTime == "" && timeKey == "end_time" {
					if _, exists := item.Fields[timeKey]; exists && item.Fields[timeKey] == "" {
						item.Fields[timeKey] = nil
					}
				}
			}
		}
	}
	return nil
}

// Equal JSON values remain read-only-safe after a transport changes numeric Go
// types or spelling (for example 1, 1.0 and json.Number("1e0")).
func equalJSON(a, b any) bool {
	decode := func(value any) any {
		var decoded any
		d := json.NewDecoder(strings.NewReader(JSON(value)))
		d.UseNumber()
		_ = d.Decode(&decoded)
		return decoded
	}
	var equal func(any, any) bool
	equal = func(a, b any) bool {
		switch x := a.(type) {
		case json.Number:
			y, ok := b.(json.Number)
			if !ok {
				return false
			}
			xn, xok := new(big.Rat).SetString(string(x))
			yn, yok := new(big.Rat).SetString(string(y))
			return xok && yok && xn.Cmp(yn) == 0
		case map[string]any:
			y, ok := b.(map[string]any)
			if !ok || len(x) != len(y) {
				return false
			}
			for key, value := range x {
				other, exists := y[key]
				if !exists || !equal(value, other) {
					return false
				}
			}
			return true
		case []any:
			y, ok := b.([]any)
			if !ok || len(x) != len(y) {
				return false
			}
			for i, value := range x {
				if !equal(value, y[i]) {
					return false
				}
			}
			return true
		default:
			return a == b
		}
	}
	return equal(decode(a), decode(b))
}

func validateItem(d model.Definition, old, item model.Item, exists bool) error {
	declared := map[string]model.Field{}
	for _, field := range d.Fields {
		declared[field.Path] = field
	}
	for name, value := range item.Fields {
		previous, known := old.Fields[name]
		if known && equalJSON(previous, value) {
			continue
		}
		field, ok := declared[name]
		if !ok || !field.Editable {
			return fault("protected_field", "Only declared editable fields may change: "+name)
		}
	}
	for _, k := range []string{"protected", "source_owned"} {
		if !equalJSON(item.Fields[k], old.Fields[k]) {
			return fault("protected_field", "Source metadata cannot be edited")
		}
	}
	for _, f := range d.Fields {
		value, ok := item.Fields[f.Path]
		if f.Required && (!ok || value == nil || value == "") {
			return fault("required_field", f.Label+" is required")
		}
		if !ok {
			continue
		}
		if !f.Editable && (!exists || !equalJSON(value, old.Fields[f.Path])) {
			return fault("protected_field", f.Label+" is source-owned")
		}
		if len(f.Enum) > 0 && !slices.Contains(f.Enum, fmt.Sprint(value)) {
			return fault("invalid_field", f.Label+" has an unsupported value")
		}
	}
	compiled, err := compiledSchema(d.SchemaRef)
	if err != nil {
		return err
	}
	var fields any
	json.Unmarshal([]byte(JSON(item.Fields)), &fields)
	if err = compiled.Validate(fields); err != nil {
		return fault("invalid_fields", err.Error())
	}
	if d.ID == "time_entries" {
		startRaw := stringValue(item.Fields, "start_time")
		startAt, parseErr := time.Parse(time.RFC3339Nano, startRaw)
		if parseErr != nil {
			return fault("invalid_time", "start_time must be RFC3339 with timezone")
		}
		if endVal, ok := item.Fields["end_time"]; ok && endVal != nil {
			endRaw, okStr := endVal.(string)
			if !okStr {
				return fault("invalid_time", "end_time must be RFC3339 with timezone or null")
			}
			endAt, endErr := time.Parse(time.RFC3339Nano, endRaw)
			if endErr != nil {
				return fault("invalid_time", "end_time must be RFC3339 with timezone")
			}
			if endAt.Before(startAt) {
				return fault("invalid_range", "End time cannot precede start time")
			}
		}
	}
	for _, b := range d.Behaviors {
		switch b.Kind {
		case "document":
		case "status":
			v := fmt.Sprint(item.Fields[b.Field])
			previous := fmt.Sprint(old.Fields[b.Field])
			if !slices.Contains(b.Values, v) {
				return fault("invalid_status", "Unsupported status")
			}
			if !exists && len(b.Values) > 0 && v != b.Values[0] {
				return fault("invalid_transition", "New items start at "+b.Values[0])
			}
			if exists && v != previous && !slices.Contains(b.Transitions[previous], v) {
				return fault("invalid_transition", "Status transition is not allowed")
			}
		default:
			return fault("unsupported_behavior", "This runtime cannot edit this behavior")
		}
	}
	return nil
}
