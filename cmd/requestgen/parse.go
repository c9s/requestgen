package main

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fatih/camelcase"
	"github.com/fatih/structtag"
	"golang.org/x/time/rate"
)

// This file holds side-effect-free helpers used by the generator.
// They take plain values and return plain values (or an error), so they can be
// unit-tested without loading Go packages.

// parseRateLimiter parses the -rateLimiter flag value in the "L+N/M" format,
// where L is the burst, N is the number of events and M is the time window
// (e.g. "3+2/1s" means burst 3, 2 events per second).
func parseRateLimiter(s string) (rate.Limit, int64, error) {
	m := rateLimiterRegex.FindStringSubmatch(s)
	if len(m) != 4 {
		return 0, 0, fmt.Errorf("%q is an unexpected format of rateLimiter flag, MUST be L+N/M", s)
	}

	burst, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to parse burst %s to int: %w", m[1], err)
	}

	n, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to parse events count %s to int: %w", m[2], err)
	}

	if n <= 0 {
		return 0, 0, fmt.Errorf("events count of rateLimiter flag %q must be greater than 0", s)
	}

	d, err := time.ParseDuration(m[3])
	if err != nil {
		return 0, 0, fmt.Errorf("failed to parse time interval %s to duration: %w", m[3], err)
	}

	return rate.Every(d / time.Duration(n)), burst, nil
}

// fieldNames derives the setter name, the adder name (used for slice fields)
// and the default parameter key from a struct field name.
//
// Exported field "FooBar": setter "SetFooBar", key "fooBar".
// Unexported field "fooBar": setter "FooBar", key "fooBar".
func fieldNames(name string) (setterName, adderName, defaultKey string) {
	ss := camelcase.Split(name)

	if ast.IsExported(name) {
		ss[0] = strings.ToLower(ss[0])
		setterName = "Set" + name
		defaultKey = strings.Join(ss, "")
	} else {
		ss[0] = strings.Title(ss[0]) //nolint:staticcheck // ASCII identifiers only
		setterName = strings.Join(ss, "")
		defaultKey = name
	}

	adderName = "Add" + strings.Join(ss, "")
	return setterName, adderName, defaultKey
}

// fieldTags is the parsed form of a request struct field's tags.
type fieldTags struct {
	// Tags is the full tag set, used by the validValues and default parsers.
	Tags *structtag.Tags

	// Key is the parameter name given in the param tag; empty if not given.
	Key string

	Required     bool
	Query        bool
	Slug         bool
	Milliseconds bool
	Seconds      bool

	DefaultValuer string
	TimeFormat    string
}

// parseFieldTags parses a raw struct tag (with or without the surrounding
// backquotes). It returns a nil *fieldTags and a nil error when the field has
// no param tag, which means the field is not a request parameter.
func parseFieldTags(raw string) (*fieldTags, error) {
	tags, err := structtag.Parse(strings.Trim(raw, "`"))
	if err != nil {
		return nil, fmt.Errorf("struct tag parse error, tag: %s: %w", raw, err)
	}

	paramTag, err := tags.Get("param")
	if err != nil {
		return nil, nil
	}

	ft := &fieldTags{
		Tags:         tags,
		Key:          paramTag.Name,
		Required:     paramTag.HasOption("required"),
		Query:        paramTag.HasOption("query"),
		Slug:         paramTag.HasOption("slug"),
		Milliseconds: paramTag.HasOption("milliseconds"),
		Seconds:      paramTag.HasOption("seconds"),
	}

	if t, _ := tags.Get("defaultValuer"); t != nil {
		ft.DefaultValuer = t.Value()
	}

	if t, _ := tags.Get("timeFormat"); t != nil {
		ft.TimeFormat = parseTimeFormat(t.Value())
	}

	return ft, nil
}

// validate checks the tag options against the field type.
func (ft *fieldTags) validate(isTime bool) error {
	if !isTime && (ft.Milliseconds || ft.Seconds) {
		return fmt.Errorf("milliseconds/seconds option is not valid for non time.Time type field")
	}

	switch ft.DefaultValuer {
	case "", "now()", "now", "uuid()", "uuid", "method()", "method":
	default:
		return fmt.Errorf("invalid default valuer: %v", ft.DefaultValuer)
	}

	return nil
}

// imports returns the packages the generated code needs for this field.
func (ft *fieldTags) imports(isTime bool) []string {
	var pkgs []string
	if isTime {
		pkgs = append(pkgs, "time")
		if ft.Milliseconds || ft.Seconds {
			pkgs = append(pkgs, "strconv")
		}
	}

	switch ft.DefaultValuer {
	case "now()", "now":
		pkgs = append(pkgs, "time")
	case "uuid()", "uuid":
		pkgs = append(pkgs, "github.com/google/uuid")
	}

	return pkgs
}

// outputFileName returns the default output path for the generated code,
// e.g. ("./api", "PlaceOrderRequest") -> "api/place_order_request_requestgen.go".
func outputFileName(dir, typeName string) string {
	base := strings.Join(camelcase.Split(typeName), "_") + outputSuffix
	return filepath.Join(dir, strings.ToLower(base))
}
