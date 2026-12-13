package main

// shapes.go turns a type written in the source into the JSON Schema the list of methods describes a value with.

import (
	"slices"
	"strings"

	"github.com/katbyte/pandorest/python"
)

// described is a value as the list of methods describes one: JSON Schema, with the name and whether it is needed marked on a parameter and on a
// record's field.
type described struct {
	Type                 string                `json:"type,omitempty"`
	Format               string                `json:"format,omitempty"`
	Title                string                `json:"title,omitempty"`
	Enum                 []string              `json:"enum,omitempty"`
	Items                *described            `json:"items,omitempty"`
	Properties           map[string]*described `json:"properties,omitempty"`
	AdditionalProperties *described            `json:"additionalProperties,omitempty"`
	AnyOf                []*described          `json:"anyOf,omitempty"`
	Name                 string                `json:"_name_,omitempty"`
	Required             *bool                 `json:"_required_,omitempty"`
}

// plain are the names that are one JSON type each.
var plain = map[string]string{
	"str": "string", "int": "integer", "float": "number", "bool": "boolean", "None": "null",
	"dict": "object", "Mapping": "object", "MutableMapping": "object",
	"list": "array", "tuple": "array", "set": "array", "frozenset": "array", "Sequence": "array", "Iterable": "array",
}

// untyped are the names that say nothing of the value: it may be anything.
var untyped = map[string]bool{"Any": true, "object": true, "Hashable": true}

// shaper turns types into schemas, noting every name it could not read.
type shaper struct {
	src    *source
	unread map[string]int
	// the records being described, so one that holds itself is described the second time by its title alone
	within []string
	// where the type being described is written, for a name that cannot be read to say
	where string
}

// describe is the schema of a type written in the source. One it cannot read is a value that may be anything, and is noted.
func (sh *shaper) describe(e *python.Expr) *described {
	if e == nil {
		return &described{}
	}

	switch e.Kind {
	case python.ExprConstant:
		if e.Written == "None" {
			return &described{Type: "null"}
		}
	case python.ExprText:
		// a type named before it is made, as "Device"
		if inner, err := python.ParseExpr(e.Text); err == nil {
			return sh.describe(inner)
		}
	case python.ExprOr:
		return sh.union(e.Parts)
	case python.ExprName, python.ExprAttribute:
		return sh.named(python.NameOf(e))
	case python.ExprSubscript:
		return sh.subscript(e)
	default:
	}

	sh.note("an expression the reader does not know, at " + sh.where)

	return &described{}
}

// named is the schema of a plain name: a JSON type, a record, an enum or a type given a name.
func (sh *shaper) named(n string) *described {
	if t, ok := plain[n]; ok {
		return &described{Type: t}
	}
	if untyped[n] {
		return &described{}
	}
	if a, ok := sh.src.aliases[n]; ok {
		d := sh.describe(a)
		if len(d.Enum) > 0 {
			d.Title = n
		}

		return d
	}
	if c, ok := sh.src.classes[n]; ok {
		return sh.class(c)
	}

	sh.note(n)

	return &described{}
}

// subscript is the schema of a type with arguments: list[X], dict[str, X], X | None written as Optional[X], Literal["a", "b"].
func (sh *shaper) subscript(e *python.Expr) *described {
	args := e.Parts
	if len(args) == 1 && args[0].Kind == python.ExprTuple {
		args = args[0].Parts
	}

	switch n := python.NameOf(e.Of); n {
	case "Optional":
		return sh.union(append(slices.Clone(args), &python.Expr{Kind: python.ExprConstant, Written: "None"}))
	case "Union":
		return sh.union(args)
	case "Literal":
		return literal(args)
	case "ClassVar", "Final", "Annotated", "Required", "NotRequired", "ReadOnly":
		if len(args) > 0 {
			return sh.describe(args[0])
		}
	default:
		t, ok := plain[n]
		if !ok {
			break
		}
		d := &described{Type: t}
		switch {
		case t == "array" && len(args) > 0:
			// tuple[X, ...] and list[X] hold X; a tuple of several kinds is a list of any of them
			items := args
			if n == "tuple" && len(items) == 2 && isEllipsis(items[1]) {
				items = items[:1]
			}
			d.Items = sh.union(items)
		case t == "object" && len(args) == 2:
			d.AdditionalProperties = sh.describe(args[1])
		default:
		}

		return d
	}

	sh.note(python.NameOf(e.Of) + "[...]")

	return &described{}
}

// union is the schema of a value that is one of several types. One type alone is itself; an enum and the text it is sent as are the enum.
func (sh *shaper) union(parts []*python.Expr) *described {
	var out []*described
	for _, p := range parts {
		d := sh.describe(p)
		if d.Type == "" && len(d.AnyOf) == 0 && d.Title == "" && len(d.Enum) == 0 {
			// one part that may be anything makes the whole anything
			return &described{}
		}
		if len(d.AnyOf) > 0 && d.Title == "" {
			out = append(out, d.AnyOf...)

			continue
		}
		out = append(out, d)
	}

	// JobStatus | str: an enum also taken as plain text is the text, which the enum's constants still fit
	if i := slices.IndexFunc(out, func(d *described) bool { return d.Type == "string" && len(d.Enum) == 0 }); i >= 0 {
		out = slices.DeleteFunc(out, func(d *described) bool { return d.Type == "string" && len(d.Enum) > 0 })
	}
	out = slices.CompactFunc(out, func(a, b *described) bool {
		return a.Type == b.Type && a.Title == "" && b.Title == "" && a.Type != "array" && a.Type != "object"
	})

	if len(out) == 1 {
		return out[0]
	}

	return &described{AnyOf: out}
}

// isEllipsis reports whether an expression is ..., which the parser reads as a constant with nothing written.
func isEllipsis(e *python.Expr) bool {
	return e.Kind == python.ExprConstant && e.Written == ""
}

// literal is the schema of Literal["a", "b"]: a text that is one of those, or, for a Literal of anything but texts, a value of their type.
func literal(args []*python.Expr) *described {
	var texts []string
	for _, a := range args {
		if a.Kind != python.ExprText {
			return &described{}
		}
		texts = append(texts, a.Text)
	}

	return &described{Type: "string", Enum: texts}
}

// class is the schema of a class: an object of its fields, an enum of its values, or anything for a class that is neither.
func (sh *shaper) class(c *class) *described {
	switch c.Kind {
	case classEnum:
		return &described{Type: "string", Title: c.Name, Enum: slices.Clone(c.Values)}
	case classRecord, classTypedDict:
	default:
		sh.note(c.Name)

		return &described{}
	}

	if slices.Contains(sh.within, c.Name) {
		return &described{Type: "object", Title: c.Name}
	}
	sh.within = append(sh.within, c.Name)
	defer func() { sh.within = sh.within[:len(sh.within)-1] }()

	d := &described{Type: "object", Title: c.Name, Properties: map[string]*described{}}
	for _, f := range c.Fields {
		if strings.HasPrefix(f.Name, "_") {
			continue
		}
		sh.where = c.Name + "." + f.Name
		p := sh.describe(f.Type)
		p.Name, p.Required = f.Name, new(c.fieldAlwaysSent(f, p))
		d.Properties[f.Name] = p
	}

	return d
}

// fieldAlwaysSent reports whether a field is in everything a record is sent as. One left out when it holds None or its default may be missing,
// as may every key of a TypedDict whose keys are not all needed.
func (c *class) fieldAlwaysSent(f classField, d *described) bool {
	switch {
	case c.Kind == classTypedDict:
		return !c.Partial
	case c.OmitDefault && f.HasDefault:
		return false
	case c.OmitNone && nullable(d):
		return false
	default:
		return true
	}
}

// nullable reports whether a value may be None.
func nullable(d *described) bool {
	return d.Type == "null" || slices.ContainsFunc(d.AnyOf, func(a *described) bool { return a.Type == "null" })
}

// note counts a name the reader could not turn into a type.
func (sh *shaper) note(name string) {
	sh.unread[name]++
}
