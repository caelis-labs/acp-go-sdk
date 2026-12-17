package emit

import (
	"encoding/json"
	"slices"
	"sort"

	"github.com/caelis-labs/acp-go-sdk/cmd/generate/internal/ir"
	"github.com/caelis-labs/acp-go-sdk/cmd/generate/internal/load"
	"github.com/caelis-labs/acp-go-sdk/cmd/generate/internal/util"
)

func emitBoundedStringDecode(f *File, name string, def *load.Definition) {
	f.Func().Params(Id("v").Op("*").Id(name)).Id("UnmarshalJSON").Params(Id("b").Index().Byte()).Error().BlockFunc(func(g *Group) {
		g.Var().Id("value").Op("*").String()
		g.If(List(Id("err")).Op(":=").Qual("encoding/json", "Unmarshal").Call(Id("b"), Op("&").Id("value")), Id("err").Op("!=").Nil()).Block(Return(Id("err")))
		g.If(Id("value").Op("==").Nil()).Block(Return(Qual("fmt", "Errorf").Call(Lit(name + " must be a string"))))
		g.Id("length").Op(":=").Qual("unicode/utf8", "RuneCountInString").Call(Op("*").Id("value"))
		if def.MinLength > 0 {
			g.If(Id("length").Op("<").Lit(def.MinLength)).Block(Return(Qual("fmt", "Errorf").Call(Lit(name+" requires at least %d characters"), Lit(def.MinLength))))
		}
		if def.MaxLength > 0 {
			g.If(Id("length").Op(">").Lit(def.MaxLength)).Block(Return(Qual("fmt", "Errorf").Call(Lit(name+" allows at most %d characters"), Lit(def.MaxLength))))
		}
		g.Op("*").Id("v").Op("=").Id(name).Call(Op("*").Id("value"))
		g.Return(Nil())
	})
	f.Line()
}

// Stable receivers retain their established recovery policy. Experimental v2
// follows every recovery hint in its pinned schema. Executable/session inputs
// remain strict, including null elements in otherwise valid arrays.
func displayRecoveryProperties(schema *load.Schema, def *load.Definition) []string {
	var names []string
	p := def.Properties
	if schema.Version == 2 || def.XMethod == "auth/status" || def.XMethod == "auth/status_update" ||
		def.XMethod == "session/options" || def == schema.Defs["SessionOptionsCapabilities"] || def == schema.Defs["SessionOptionsResponse"] ||
		def.XMethod == "session/set_title" || def == schema.Defs["SessionTitleCapabilities"] ||
		def == schema.Defs["AuthAccount"] || def == schema.Defs["AuthStatusCapabilities"] {
		for name, prop := range p {
			if prop.DeserializeDefaultOnError || prop.DeserializeSkipInvalidItems || ir.PrimaryType(prop) == "null" {
				names = append(names, name)
			}
		}
		sort.Strings(names)
		return names
	}
	switch {
	case def.XMethod == "initialize" && p["authMethods"] != nil:
		// Dropping an unusable terminal auth method must not turn it into
		// agent auth or prevent the client from using a valid sibling method.
		names = []string{"authMethods"}
	case p["compactionId"] != nil && p["status"] != nil:
		names = []string{"_meta", "error", "summary"}
	case p["severity"] != nil && p["title"] != nil:
		names = []string{"_meta", "description"}
	case p["compactionId"] != nil && p["content"] != nil:
		names = []string{"_meta"}
	case p["subagents"] != nil && p["plan"] != nil:
		names = []string{"plan", "subagents"}
	case p["compaction"] != nil && p["notices"] != nil:
		names = []string{"compaction", "notices"}
	case p["stopReason"] != nil:
		names = []string{"stopReason", "error"}
	}
	if metadataPatchObject(p) {
		for name, prop := range p {
			if includesNull(prop) && !slices.Contains(def.Required, name) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		sort.Strings(names)
	}
	var result []string
	for _, name := range names {
		if prop := p[name]; prop != nil && (prop.DeserializeDefaultOnError || ir.PrimaryType(prop) == "null") {
			result = append(result, name)
		}
	}
	return result
}

func emitDisplayRecoveryDecode(g *Group, schema *load.Schema, def *load.Definition) {
	if schema.Version == 1 && def == schema.Defs["AgentCapabilities"] {
		if emitStableAgentCapabilitiesDecode(g, schema) {
			return
		}
	}
	names := displayRecoveryProperties(schema, def)
	if len(names) == 0 {
		g.If(List(Id("err")).Op(":=").Qual("encoding/json", "Unmarshal").Call(Id("b"), Op("&").Id("a")), Id("err").Op("!=").Nil()).Block(Return(Id("err")))
		return
	}
	fields := []Code{Id("Alias")}
	for _, name := range names {
		fields = append(fields, Id(util.ToExportedField(name)).Qual("encoding/json", "RawMessage").Tag(map[string]string{"json": name}))
	}
	g.Var().Id("raw").Struct(fields...)
	g.If(List(Id("err")).Op(":=").Qual("encoding/json", "Unmarshal").Call(Id("b"), Op("&").Id("raw")), Id("err").Op("!=").Nil()).Block(Return(Id("err")))
	g.Id("a").Op("=").Id("raw").Dot("Alias")
	for _, name := range names {
		prop := def.Properties[name]
		field := util.ToExportedField(name)
		g.BlockFunc(func(h *Group) {
			if ir.PrimaryType(prop) == "null" {
				return // The idle "none" variant ignores a malformed stop reason.
			}
			if ir.PrimaryType(prop) == "array" && prop.DeserializeSkipInvalidItems {
				if !prop.DeserializeDefaultOnError {
					h.If(List(Id("rawValue"), Id("present")).Op(":=").Id("m").Index(Lit(name)), Id("present")).BlockFunc(func(check *Group) {
						check.Var().Id("items").Index().Qual("encoding/json", "RawMessage")
						check.If(Qual("encoding/json", "Unmarshal").Call(Id("rawValue"), Op("&").Id("items")).Op("!=").Nil().Op("||").Id("items").Op("==").Nil()).Block(Return(Qual("fmt", "Errorf").Call(Lit(name + " must be an array"))))
					})
				}
				h.Var().Id("items").Index().Qual("encoding/json", "RawMessage")
				h.If(Qual("encoding/json", "Unmarshal").Call(Id("raw").Dot(field), Op("&").Id("items")).Op("==").Nil().Op("&&").Id("items").Op("!=").Nil()).BlockFunc(func(array *Group) {
					array.Id("a").Dot(field).Op("=").Make(jenTypeFor(prop), Lit(0), Id("len").Call(Id("items")))
					array.For(List(Id("_"), Id("item")).Op(":=").Range().Id("items")).BlockFunc(func(loop *Group) {
						loop.Var().Id("value").Add(jenTypeFor(prop.Items))
						loop.If(Qual("encoding/json", "Unmarshal").Call(Id("item"), Op("&").Id("value")).Op("==").Nil()).Block(
							Id("a").Dot(field).Op("=").Append(Id("a").Dot(field), Id("value")),
						)
					})
				})
				if prop.MinItems > 0 {
					h.If(Id("len").Call(Id("a").Dot(field)).Op("<").Lit(prop.MinItems)).Block(Return(Qual("fmt", "Errorf").Call(Lit(name+" requires at least %d valid items"), Lit(prop.MinItems))))
				}
			} else {
				// Decode into a temporary: encoding/json may partially populate a
				// value before returning an error, which must not leak into recovery.
				h.Var().Id("value").Add(jenTypeForProperty(name, prop))
				condition := Qual("encoding/json", "Unmarshal").Call(Id("raw").Dot(field), Op("&").Id("value")).Op("==").Nil()
				if prop.Minimum != nil && includesNull(prop) {
					condition = condition.Op("&&").Parens(Id("value").Op("==").Nil().Op("||").Op("*").Id("value").Op(">=").Lit(int(*prop.Minimum)))
				}
				h.If(condition).Block(
					Id("a").Dot(field).Op("=").Id("value"),
				)
			}
		})
	}
}

// Recover malformed optional entries in the envelope while keeping the stable
// capability groups embeddable with ordinary JSON decoding.
func emitStableAgentCapabilitiesDecode(g *Group, schema *load.Schema) bool {
	type entry struct {
		groupJSON  string
		groupType  string
		fieldNames []string
	}
	entries := []entry{
		{"auth", "AgentAuthCapabilities", []string{"status"}},
		{"sessionCapabilities", "SessionCapabilities", []string{"title", "options"}},
	}
	fields := []Code{Id("Alias")}
	var assignments []Code
	for _, e := range entries {
		group := schema.Defs[e.groupType]
		if group == nil {
			continue
		}
		groupField := util.ToExportedField(e.groupJSON)
		members := []Code{Id(e.groupType)}
		var recovered []Code
		for _, name := range e.fieldNames {
			prop := group.Properties[name]
			if prop == nil || !prop.DeserializeDefaultOnError {
				continue
			}
			field := util.ToExportedField(name)
			members = append(members, Id(field).Qual("encoding/json", "RawMessage").Tag(map[string]string{"json": name}))
			recovered = append(recovered,
				Var().Id(name).Add(jenTypeForProperty(name, prop)),
				If(Id("raw").Dot(groupField).Dot(field).Op("!=").Nil().Op("&&").
					Qual("encoding/json", "Unmarshal").Call(Id("raw").Dot(groupField).Dot(field), Op("&").Id(name)).Op("==").Nil()).Block(
					Id("a").Dot(groupField).Dot(field).Op("=").Id(name),
				))
		}
		if len(recovered) == 0 {
			continue
		}
		fields = append(fields, Id(groupField).Struct(members...).Tag(map[string]string{"json": e.groupJSON}))
		assignments = append(assignments, Id("a").Dot(groupField).Op("=").Id("raw").Dot(groupField).Dot(e.groupType))
		assignments = append(assignments, recovered...)
	}
	if len(assignments) == 0 {
		return false
	}
	g.Var().Id("raw").Struct(fields...)
	g.If(List(Id("err")).Op(":=").Qual("encoding/json", "Unmarshal").Call(Id("b"), Op("&").Id("raw")), Id("err").Op("!=").Nil()).Block(Return(Id("err")))
	g.Id("a").Op("=").Id("raw").Dot("Alias")
	for _, assignment := range assignments {
		g.Add(assignment)
	}
	return true
}

func strictReceiverProperties(def *load.Definition) []string {
	p := def.Properties
	var names []string
	switch {
	case def.XMethod == "terminal/create":
		names = []string{"args", "env", "cwd", "outputByteLimit"}
	case def.XMethod == "fs/read_text_file":
		names = []string{"line", "limit"}
	case p["cwd"] != nil && (p["mcpServers"] != nil || (p["additionalDirectories"] != nil && !p["additionalDirectories"].DeserializeDefaultOnError)):
		names = []string{"mcpServers", "additionalDirectories"}
	case p["args"] != nil && p["env"] != nil && (p["command"] != nil || p["id"] != nil):
		names = []string{"args", "env"}
	case p["url"] != nil && p["headers"] != nil && p["name"] != nil:
		names = []string{"headers"}
	}
	return names
}

// Official receivers use DefaultOnNull for action lists/maps even though the
// JSON Schema describes their non-null shape. Malformed non-null values remain
// errors; null is empty, and null elements are never silently coerced.
func receiverNullIsEmpty(def *load.Definition, name string) bool {
	prop := def.Properties[name]
	return prop != nil && prop.DeserializeDefaultOnNull
}

func emitReceiverNullDefaults(g *Group, def *load.Definition) {
	for _, name := range def.Required {
		if receiverNullIsEmpty(def, name) && ir.PrimaryType(def.Properties[name]) == "array" {
			field := util.ToExportedField(name)
			g.If(Id("a").Dot(field).Op("==").Nil()).Block(Id("a").Dot(field).Op("=").Make(jenTypeFor(def.Properties[name]), Lit(0)))
		}
	}
}

func emitReceiverPropertyChecks(g *Group, schema *load.Schema, def *load.Definition) {
	// Setup requests reject duplicate config IDs across all variants, including raw v2 extensions.
	if prop := def.Properties["configOptions"]; prop != nil && prop.Items != nil && prop.Items.Ref == "#/$defs/InitialSessionConfigOption" {
		g.If(List(Id("raw"), Id("ok")).Op(":=").Id("m").Index(Lit("configOptions")), Id("ok")).Block(
			Var().Id("entries").Index().Struct(Id("ConfigId").Op("*").String().Tag(map[string]string{"json": "configId"})),
			If(Id("err").Op(":=").Qual("encoding/json", "Unmarshal").Call(Id("raw"), Op("&").Id("entries")), Id("err").Op("!=").Nil()).Block(Return(Id("err"))),
			Id("seen").Op(":=").Make(Map(String()).Bool(), Id("len").Call(Id("entries"))),
			For(List(Id("_"), Id("entry")).Op(":=").Range().Id("entries")).Block(
				If(Id("entry").Dot("ConfigId").Op("==").Nil().Op("||").Id("seen").Index(Op("*").Id("entry").Dot("ConfigId"))).Block(Return(Qual("errors", "New").Call(Lit("missing or duplicate configId")))),
				Id("seen").Index(Op("*").Id("entry").Dot("ConfigId")).Op("=").True(),
			),
		)
	}
	emitForbiddenPropertyNames(g, def.PropertyNames)
	emitConditionalPropertyChecks(g, schema, def.If, def.Then)
	for _, name := range strictReceiverProperties(def) {
		prop := def.Properties[name]
		if prop == nil {
			continue
		}
		g.BlockFunc(func(h *Group) {
			h.List(Id("raw"), Id("ok")).Op(":=").Id("m").Index(Lit(name))
			h.If(Id("ok")).BlockFunc(func(present *Group) {
				emitStrictReceiverValue(present, schema, prop, Id("raw"), receiverNullIsEmpty(def, name) || includesNull(prop))
			})
		})
	}
	// minLength is currently used by the new Notice title. Apply its declared
	// constraint to both standalone objects and inherited union variants.
	keys := make([]string, 0, len(def.Properties))
	for name := range def.Properties {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		prop := def.Properties[name]
		if prop.Minimum != nil && *prop.Minimum > 0 && !slices.Contains(displayRecoveryProperties(schema, def), name) {
			g.BlockFunc(func(h *Group) {
				h.If(List(Id("raw"), Id("ok")).Op(":=").Id("m").Index(Lit(name)), Id("ok")).Block(
					Var().Id("value").Int64(),
					If(Qual("encoding/json", "Unmarshal").Call(Id("raw"), Op("&").Id("value")).Op("!=").Nil().Op("||").Id("value").Op("<").Lit(int(*prop.Minimum))).Block(Return(Qual("fmt", "Errorf").Call(Lit(name+" is out of range")))),
				)
			})
		}
		if prop.MinItems > 0 {
			g.If(List(Id("raw"), Id("ok")).Op(":=").Id("m").Index(Lit(name)), Id("ok")).Block(
				Var().Id("items").Index().Qual("encoding/json", "RawMessage"),
				If(Qual("encoding/json", "Unmarshal").Call(Id("raw"), Op("&").Id("items")).Op("!=").Nil().Op("||").Id("len").Call(Id("items")).Op("<").Lit(prop.MinItems)).Block(Return(Qual("fmt", "Errorf").Call(Lit(name+" requires at least %d items"), Lit(prop.MinItems)))),
			)
		}
		if prop.MinLength <= 0 {
			continue
		}
		g.BlockFunc(func(h *Group) {
			h.If(List(Id("raw"), Id("ok")).Op(":=").Id("m").Index(Lit(name)), Id("ok")).Block(
				Var().Id("value").String(),
				If(Qual("encoding/json", "Unmarshal").Call(Id("raw"), Op("&").Id("value")).Op("!=").Nil().Op("||").Qual("unicode/utf8", "RuneCountInString").Call(Id("value")).Op("<").Lit(prop.MinLength)).Block(
					Return(Qual("fmt", "Errorf").Call(Lit(name+" is too short"))),
				),
			)
		})
	}
}

// The v2 schema forbids named properties on otherwise open objects. Presence
// is forbidden even when the corresponding value is null.
func emitForbiddenPropertyNames(g *Group, names *load.Definition) {
	if names == nil || names.Not == nil {
		return
	}
	for _, value := range append([]any{names.Not.Const}, names.Not.Enum...) {
		if name, ok := value.(string); ok {
			g.If(List(Id("_"), Id("present")).Op(":=").Id("m").Index(Lit(name)), Id("present")).Block(
				Return(Qual("fmt", "Errorf").Call(Lit(name + " is not allowed"))),
			)
		}
	}
}

// Handle the pinned schema's property discriminator with a conditional
// required payload reference (used by v2 negotiation errors).
func emitConditionalPropertyChecks(g *Group, schema *load.Schema, predicate, consequent *load.Definition) {
	if predicate == nil || consequent == nil || len(predicate.Properties) != 1 {
		return
	}
	for name, property := range predicate.Properties {
		if property.Const == nil {
			return
		}
		match, err := json.Marshal(property.Const)
		if err != nil {
			return
		}
		g.If(Qual("bytes", "Equal").Call(
			Qual("bytes", "TrimSpace").Call(Id("m").Index(Lit(name))),
			Index().Byte().Parens(Lit(string(match))),
		)).BlockFunc(func(h *Group) {
			emitRequiredPresenceChecks(h, schema, consequent)
			for _, field := range consequent.Required {
				value := consequent.Properties[field]
				if value == nil || value.Ref == "" {
					continue
				}
				h.Block(
					Var().Id("value").Add(jenTypeFor(value)),
					If(Id("err").Op(":=").Qual("encoding/json", "Unmarshal").Call(Id("m").Index(Lit(field)), Op("&").Id("value")), Id("err").Op("!=").Nil()).Block(
						Return(Qual("fmt", "Errorf").Call(Lit(field+": %w"), Id("err"))),
					),
				)
			}
		})
	}
}

func needsReceiverDecode(schema *load.Schema, def *load.Definition) bool {
	if len(strictReceiverProperties(def)) > 0 || len(displayRecoveryProperties(schema, def)) > 0 {
		return true
	}
	for _, prop := range def.Properties {
		if (prop.Minimum != nil && *prop.Minimum > 0) || prop.MinLength > 0 || prop.MinItems > 0 || ir.PrimaryType(prop) == "null" {
			return true
		}
	}
	return false
}

func emitStrictReceiverValue(g *Group, schema *load.Schema, prop *load.Definition, raw Code, allowNull bool) {
	isNull := Qual("bytes", "Equal").Call(Qual("bytes", "TrimSpace").Call(raw), Index().Byte().Parens(Lit("null")))
	check := func(h *Group) {
		h.If(isNull).Block(Return(Qual("errors", "New").Call(Lit("invalid null action value"))))
		switch ir.PrimaryType(prop) {
		case "array":
			h.Var().Id("items").Index().Qual("encoding/json", "RawMessage")
			h.If(List(Id("err")).Op(":=").Qual("encoding/json", "Unmarshal").Call(raw, Op("&").Id("items")), Id("err").Op("!=").Nil()).Block(Return(Id("err")))
			h.For(List(Id("_"), Id("item")).Op(":=").Range().Id("items")).BlockFunc(func(loop *Group) {
				emitStrictReceiverValue(loop, schema, prop.Items, Id("item"), false)
			})
		case "object":
			if additional, ok := prop.AdditionalProperties.(map[string]any); ok {
				if additional["type"] == "string" {
					h.Var().Id("items").Map(String()).Qual("encoding/json", "RawMessage")
					h.If(List(Id("err")).Op(":=").Qual("encoding/json", "Unmarshal").Call(raw, Op("&").Id("items")), Id("err").Op("!=").Nil()).Block(Return(Id("err")))
					h.For(List(Id("_"), Id("item")).Op(":=").Range().Id("items")).BlockFunc(func(loop *Group) {
						emitStrictReceiverValue(loop, schema, &load.Definition{Type: "string"}, Id("item"), false)
					})
					return
				}
			}
			fallthrough
		default:
			h.Var().Id("value").Add(jenTypeFor(prop))
			h.If(List(Id("err")).Op(":=").Qual("encoding/json", "Unmarshal").Call(raw, Op("&").Id("value")), Id("err").Op("!=").Nil()).Block(Return(Id("err")))
		}
	}
	if allowNull {
		g.If(Op("!").Add(isNull)).BlockFunc(check)
	} else {
		check(g)
	}
}
