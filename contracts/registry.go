// Package contracts embeds the immutable bundled registry and local schemas.
package contracts

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
)

//go:embed streams/*.json schemas/*.json openapi.yaml
var Files embed.FS

var stableID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

// Defaults reads supplied definitions, in deterministic identity order.
func Defaults() ([]model.Definition, error) {
	names, err := fs.Glob(Files, "streams/*.json")
	if err != nil {
		return nil, err
	}
	defs := make([]model.Definition, 0, len(names))
	for _, name := range names {
		data, err := Files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var def model.Definition
		if err := json.Unmarshal(data, &def); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err := ValidateDefinition(def); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		def.Revision = DefinitionRevision(def)
		defs = append(defs, def)
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].ID < defs[j].ID })
	return defs, nil
}

// Schema never follows URLs or path references. References are allowlisted IDs.
func Schema(ref string) ([]byte, error) {
	if !stableID.MatchString(ref) {
		return nil, fmt.Errorf("invalid schema reference")
	}
	b, err := Files.ReadFile("schemas/" + ref + ".json")
	if err != nil {
		return nil, fmt.Errorf("schema %q is not supported", ref)
	}
	return b, nil
}

func Schemas() (map[string]json.RawMessage, error) {
	names, err := fs.Glob(Files, "schemas/*.json")
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(names))
	for _, name := range names {
		b, err := Files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		out[strings.TrimSuffix(strings.TrimPrefix(name, "schemas/"), ".json")] = b
	}
	return out, nil
}

// ValidateDefinition accepts data declarations, never adapter programs or SQL.
// Unknown display hints remain readable through the generic structured renderer.
func ValidateDefinition(d model.Definition) error {
	if !stableID.MatchString(d.ID) || d.DefinitionVersion < 1 || strings.TrimSpace(d.Label) == "" {
		return fmt.Errorf("definition needs stable id, positive version, and label")
	}
	if _, err := Schema(d.SchemaRef); err != nil {
		return err
	}
	if d.Origin != "authored" && d.Origin != "imported" && d.Origin != "derived" {
		return fmt.Errorf("invalid definition origin")
	}
	seen := map[string]bool{}
	for _, f := range d.Fields {
		if f.Path == "" || seen[f.Path] {
			return fmt.Errorf("invalid or duplicate field %q", f.Path)
		}
		seen[f.Path] = true
		switch f.Type {
		case "string", "number", "integer", "boolean", "array", "object", "date", "datetime":
		default:
			return fmt.Errorf("unsupported field type %q", f.Type)
		}
		if d.Origin != "authored" && f.Editable {
			return fmt.Errorf("source fields cannot be editable")
		}
	}
	behaviors := map[string]bool{}
	for _, b := range d.Behaviors {
		if b.Version != 1 || behaviors[b.Kind] {
			return fmt.Errorf("unsupported or duplicate behavior %q", b.Kind)
		}
		behaviors[b.Kind] = true
		switch b.Kind {
		case "document":
		case "status":
			values := map[string]bool{}
			for _, v := range b.Values {
				if v == "" || values[v] {
					return fmt.Errorf("invalid status values")
				}
				values[v] = true
			}
			if b.Field == "" || len(values) == 0 {
				return fmt.Errorf("status requires a field and values")
			}
			for from, to := range b.Transitions {
				if !values[from] {
					return fmt.Errorf("unknown transition origin")
				}
				for _, v := range to {
					if !values[v] {
						return fmt.Errorf("unknown transition destination")
					}
				}
			}
		default:
			return fmt.Errorf("unsupported behavior %q", b.Kind)
		}
	}
	for _, c := range d.Calculations {
		if c.Version != 1 {
			return fmt.Errorf("unsupported calculation version")
		}
		switch c.ID {
		case "count", "sum", "mean", "min", "max", "last", "preferred-source-per-day":
		default:
			return fmt.Errorf("unsupported calculation %q", c.ID)
		}
	}
	return nil
}

// DefinitionRevision identifies interpretation content across disconnected replicas.
// Integer versions are display sequence numbers; this content hash is immutable.
func DefinitionRevision(d model.Definition) string {
	d.Revision = ""
	raw, _ := json.Marshal(d)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
