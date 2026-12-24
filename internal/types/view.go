package types

import (
	"strconv"
	"strings"
)

// Derivation (SPEC.md section 8) views a type as ordinary types of the
// prelude, built from its parts. This file has their names and the labels
// that stand in them for the names of types, variants and fields.

// The view types, the class Known and what it returns, and the class of the
// types that are viewed as a text, declared in std/Std/Prelude.kelp.
var (
	ViewRecord   = prelude("Record")
	ViewField    = prelude("Field")
	ViewNoFields = prelude("NoFields")
	ViewVariants = prelude("Variants")
	ViewCase     = prelude("Case")
	ViewNoCases  = prelude("NoCases")
	ViewAsText   = prelude("AsText")

	KnownClass   = prelude("Known")
	TextualClass = prelude("Textual")
	LabelType    = prelude("Label")
	FormType     = prelude("Form")
)

// Form says how the fields of a type or a variant are written. The values
// are the tags of the prelude's type Form.
type Form uint8

const (
	FormBare   Form = iota // no fields
	FormSingle             // one unnamed field
	FormTuple              // several unnamed fields
	FormNamed              // named fields
)

// Label is the name of a type, a variant or a field, as a type.
type Label struct {
	Name string
	// External is the external name of a field or variant; HasExternal tells an empty
	// one from none.
	External    string
	HasExternal bool
	// Form is how the fields of the type or variant are written. For a field
	// it is FormNamed, or FormSingle when the field has no name.
	Form Form
}

const labelModule = "label:"

// LabelCon returns the type of a label. Two labels are the same type when
// all their parts are equal. No value has such a type.
func LabelCon(l Label) *Con {
	parts := []string{l.Name, strconv.Itoa(int(l.Form))}
	if l.HasExternal {
		parts = append(parts, l.External)
	}
	return &Con{Name: QName{Module: labelModule, Name: strings.Join(parts, "\x00")}, Kind: KStar}
}

// FieldLabel is the label of a field: a name, or a position in digits.
func FieldLabel(name string, external string, hasExternal bool) Label {
	l := Label{Name: name, External: external, HasExternal: hasExternal, Form: FormNamed}
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		l.Form = FormSingle
	}
	return l
}

// LabelOf returns the label that a type stands for.
func LabelOf(t Type) (Label, bool) {
	c, ok := Resolve(t).(*Con)
	if !ok {
		return Label{}, false
	}
	return c.Name.Label()
}

// Label returns the label a QName stands for.
func (q QName) Label() (Label, bool) {
	if q.Module != labelModule {
		return Label{}, false
	}
	parts := strings.SplitN(q.Name, "\x00", 3)
	if len(parts) < 2 {
		return Label{}, false
	}
	form, _ := strconv.Atoi(parts[1])
	l := Label{Name: parts[0], Form: Form(form)}
	if len(parts) == 3 {
		l.External, l.HasExternal = parts[2], true
	}
	return l, true
}
