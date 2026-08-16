package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// JSONSchema renders a JSON Schema (draft 2020-12) for Project, derived from the
// Go types by reflection.
//
// Deriving it rather than hand-writing it is the point: the schema, the Go
// types and the TypeScript mirror are three views of one wire format, and a
// hand-written schema is the one that silently rots. cmd/studioschema -check
// asserts the committed file still matches, so a type change that is not
// regenerated fails CI rather than shipping a lie.
//
// Reflection cannot recover semantics that live in Validate — cross-references,
// tick ordering, the audio/midi payload exclusivity — so the schema describes
// shape and scalar ranges only. It is a documentation and client-generation aid,
// not a replacement for Validate.
func JSONSchema() ([]byte, error) {
	defs := map[string]any{}
	// Inline the root rather than emitting a $ref to it: consumers and codegen
	// tools expect the top-level document's properties at the top level.
	root := structSchema(reflect.TypeOf(Project{}), defs)

	schema := map[string]any{
		"$schema":     "https://json-schema.org/draft/2020-12/schema",
		"$id":         "https://manifold.dev/studio/schema/project.v1.json",
		"title":       "Studio project document",
		"description": "Canonical representation of a Studio song. Generated from internal/studio/model by cmd/studioschema; do not edit by hand. Structural rules that reflection cannot express (cross-references, ordering, payload exclusivity) are enforced by model.Project.Validate.",
		"$defs":       defs,
	}
	for k, v := range root {
		schema[k] = v
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(schema); err != nil {
		return nil, fmt.Errorf("encode schema: %w", err)
	}
	return buf.Bytes(), nil
}

func schemaFor(t reflect.Type, defs map[string]any) map[string]any {
	switch t.Kind() {
	case reflect.Pointer:
		return schemaFor(t.Elem(), defs)
	case reflect.String:
		if enum := enumValues(t); len(enum) > 0 {
			return map[string]any{"type": "string", "enum": enum}
		}
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice:
		return map[string]any{"type": "array", "items": schemaFor(t.Elem(), defs)}
	case reflect.Map:
		return map[string]any{
			"type":                 "object",
			"additionalProperties": schemaFor(t.Elem(), defs),
		}
	case reflect.Interface:
		// `any` fields are deliberately opaque: node State and asset Provenance
		// hold shapes owned by node types and providers, not by the document.
		return map[string]any{
			"description": "Opaque value; its shape is owned by the node type or provider that wrote it.",
		}
	case reflect.Struct:
		name := t.Name()
		if name == "" {
			return map[string]any{"type": "object"}
		}
		if _, done := defs[name]; !done {
			// Reserve the slot before recursing so a self-referential type
			// terminates.
			defs[name] = map[string]any{}
			defs[name] = structSchema(t, defs)
		}
		return map[string]any{"$ref": "#/$defs/" + name}
	default:
		return map[string]any{}
	}
}

func structSchema(t reflect.Type, defs map[string]any) map[string]any {
	props := map[string]any{}
	var required []string

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if field.PkgPath != "" {
			continue
		}
		name, omitempty, ok := jsonName(field)
		if !ok {
			continue
		}
		props[name] = schemaFor(field.Type, defs)
		if !omitempty {
			required = append(required, name)
		}
	}
	sort.Strings(required)

	out := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func jsonName(field reflect.StructField) (name string, omitempty bool, ok bool) {
	tag := field.Tag.Get("json")
	if tag == "-" {
		return "", false, false
	}
	parts := strings.Split(tag, ",")
	name = parts[0]
	if name == "" {
		name = field.Name
	}
	for _, opt := range parts[1:] {
		if opt == "omitempty" {
			omitempty = true
		}
	}
	return name, omitempty, true
}

// enumValues lists the declared constants of a named string type, so the schema
// documents the valid values rather than just "string". Reflection cannot
// enumerate constants, so the sets are declared here alongside the types they
// mirror; the test below asserts every enum type is represented.
func enumValues(t reflect.Type) []string {
	switch t.Name() {
	case "Curve":
		return []string{string(CurveStep), string(CurveLinear)}
	case "Realm":
		return []string{string(RealmRT), string(RealmJob)}
	case "TrackKind":
		return []string{
			string(TrackInstrument), string(TrackAudio), string(TrackBus),
			string(TrackReturn), string(TrackMaster), string(TrackFolder),
		}
	case "MonitorMode":
		return []string{string(MonitorOff), string(MonitorIn), string(MonitorAuto)}
	case "ClipKind":
		return []string{string(ClipAudio), string(ClipMIDI)}
	case "StretchMode":
		return []string{string(StretchOff), string(StretchRepitch), string(StretchOffline)}
	case "AssetKind":
		return []string{
			string(AssetAudio), string(AssetMIDI), string(AssetPreset),
			string(AssetIR), string(AssetSoundfont), string(AssetSFZ),
		}
	default:
		return nil
	}
}
