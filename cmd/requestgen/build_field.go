package main

import (
	"fmt"
	"go/ast"
	"go/types"
)

// enumIndex holds the constant values declared for named types in the
// scanned package, keyed by the fully qualified type name
// (e.g. "github.com/c9s/requestgen/example/api.SideType").
// It is used to derive validValues for fields that do not set the tag.
type enumIndex struct {
	// names are the constant identifiers declared with the type.
	names map[string][]Literal
	// strings and ints are the literal values of string and int constants.
	strings map[string][]string
	ints    map[string][]int64
}

// validValues returns the known values of t, or nil when there are none.
func (e enumIndex) validValues(t types.Type) interface{} {
	key := t.String()
	if values, ok := e.names[key]; ok {
		return values
	}

	if isTypeString(t) {
		if values, ok := e.strings[key]; ok {
			return values
		}
	} else if isTypeInt(t) {
		if values, ok := e.ints[key]; ok {
			return values
		}
	}

	return nil
}

// fieldSpec is the input of buildField: one named field of a request struct.
type fieldSpec struct {
	Name string
	// Type is the field type from the type checker.
	Type types.Type
	// Tag is the raw struct tag, with or without the surrounding backquotes.
	Tag string
	Doc *ast.CommentGroup
}

// buildField turns a struct field into a Field and lists the packages the
// generated code needs for it. It returns a nil Field and no error when the
// field has no param tag, which means it is not a request parameter.
func buildField(spec fieldSpec, receiverName string, enums enumIndex) (*Field, []string, error) {
	ft, err := parseFieldTags(spec.Tag)
	if err != nil {
		return nil, nil, fmt.Errorf("field %s: %w", spec.Name, err)
	} else if ft == nil {
		return nil, nil, nil
	}

	setterName, sliceAdderName, jsonKey := fieldNames(spec.Name)
	if ft.Key != "" {
		jsonKey = ft.Key
	}

	f := &Field{
		Name:               spec.Name,
		ReceiverName:       receiverName,
		Type:               spec.Type,
		DocComment:         spec.Doc,
		SetterName:         setterName,
		JsonKey:            jsonKey,
		IsSlug:             ft.Slug,
		IsQuery:            ft.Query,
		Required:           ft.Required,
		IsMillisecondsTime: ft.Milliseconds,
		IsSecondsTime:      ft.Seconds,
		DefaultValuer:      ft.DefaultValuer,
		TimeFormat:         ft.TimeFormat,
	}

	// a pointer field is an optional parameter; the setter takes the element type
	f.ArgType = spec.Type
	if p, ok := spec.Type.(*types.Pointer); ok {
		f.Optional = true
		f.IsPointer = true
		f.ArgType = p.Elem()
	}

	f.ArgElemType = f.ArgType
	if s, ok := spec.Type.(*types.Slice); ok {
		f.IsSlice = true
		f.ArgElemType = s.Elem()
		f.AdderName = sliceAdderName
	}

	argKind := getBasicKind(f.ArgType)
	f.IsString = isTypeString(f.ArgType)
	f.IsInt = isTypeInt(f.ArgType)
	f.IsTime = f.ArgType.String() == "time.Time"

	if err := ft.validate(f.IsTime); err != nil {
		return nil, nil, fmt.Errorf("field %s: %w", spec.Name, err)
	}

	debugUnderlying(spec.Name, f.ArgType)

	f.ValidValues, err = parseValidValuesTag(ft.Tags, spec.Name, argKind)
	if err != nil {
		return nil, nil, fmt.Errorf("field %s: invalid validValues tag: %w", spec.Name, err)
	} else if f.ValidValues == nil {
		f.ValidValues = enums.validValues(f.ArgType)
	}

	f.Default, err = parseDefaultTag(ft.Tags, spec.Name, argKind)
	if err != nil {
		return nil, nil, fmt.Errorf("field %s: invalid default tag: %w", spec.Name, err)
	}

	return f, ft.imports(f.IsTime), nil
}
