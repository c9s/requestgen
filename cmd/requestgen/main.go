/*
requestgen generates the request builder methods.

1. it parses the struct of the given type
2. iterate and filter the fields with json tag.
3. build up the field object with the parsed metadata
4. generate the accessor method for each field
 1. pointer -> optional fields
 2. literal value -> required fields

5. parameter builder method should return one of the types:
  - url.Values
  - map[string]interface{}
*/
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	log "github.com/sirupsen/logrus"
	"golang.org/x/time/rate"

	"golang.org/x/tools/go/packages"

	"github.com/c9s/requestgen"
)

var (
	rateLimiterRegex = regexp.MustCompile(`^(\d+)\+(\d+)\/(\d+(?:ms|s))$`)
)

var outputSuffix = "_requestgen.go"

// File holds a single parsed file and associated data.
type File struct {
	pkg  *Package  // Package to which this file belongs.
	file *ast.File // Parsed AST.
}

type Package struct {
	name  string
	pkg   *packages.Package
	defs  map[*ast.Ident]types.Object
	files []*File
}

type Generator struct {
	cfg *Config

	// structTypeReceiverNames is used for collecting the receiver name of the given struct types
	structTypeReceiverNames map[string]string

	// TODO: clean up the package structure it's redundant
	pkg            *Package // Package we are scanning.
	currentPackage *packages.Package

	// usedImports is the list of imported packages that are used in the generated code
	// it maps pkg name -> package. It is shared by all generated types and
	// written once, after every type has been rendered.
	usedImports map[string]*types.Package

	// importPackages are imports required by the command line, such as the
	// packages of the response types.
	importPackages map[string]struct{}

	responseType, responseDataType types.Type

	simpleTypes          map[string]string
	simpleTypeValueNames map[string][]Literal
	stringTypeValues     map[string][]string
	intTypeValues        map[string][]int64

	rateLimiter struct {
		Rate  rate.Limit
		Burst int64
	}
}

func (g *Generator) importPackage(pkg string) {
	log.Debugf("add package import: %s", pkg)
	g.importPackages[pkg] = struct{}{}
}

// addPackage adds a type checked Package and its syntax files to the generator.
func (g *Generator) addPackage(pkg *packages.Package) {
	g.pkg = &Package{
		name:  pkg.Name,
		pkg:   pkg,
		defs:  pkg.TypesInfo.Defs,
		files: make([]*File, len(pkg.Syntax)),
	}

	for i, file := range pkg.Syntax {
		g.pkg.files[i] = &File{
			file: file,
			pkg:  g.pkg,
		}
	}
}

func (g *Generator) registerReceiverNameOfType(decl *ast.FuncDecl) bool {
	// find the receiver and use the user-defined receiver name (not type)
	// skip functions that don't have receiver
	if decl.Recv == nil || len(decl.Recv.List) == 0 {
		return false
	}

	// there will be only one element in the receiver list
	receiver := decl.Recv.List[0]

	// skip if the typeAndValue is not defined in this parsed package
	receiverTypeValue, ok := g.pkg.pkg.TypesInfo.Types[receiver.Type]
	if !ok {
		return false
	}

	if len(receiver.Names) == 0 {
		return false
	}

	// use ident to look up type
	// typeDef := g.pkg.pkg.TypesInfo.Defs[receiver.Names[0]]

	// there are 2 types of receiver type value (named type or pointer type)
	// here we record the type name -> receiver name mapping
	switch receiverType := receiverTypeValue.Type.(type) {
	case *types.Named:
		g.structTypeReceiverNames[receiverType.String()] = receiver.Names[0].String()

	case *types.Pointer:
		g.structTypeReceiverNames[receiverType.Elem().String()] = receiver.Names[0].String()
	}

	return false
}

func (g *Generator) checkClientInterface(field *ast.Field, spec *RequestSpec) {
	typeValue, ok := g.pkg.pkg.TypesInfo.Types[field.Type]
	if !ok {
		return
	}

	if isClient, authenticated := clientFieldKind(typeValue.Type); isClient {
		log.Debugf("found API client field %v -> %+v", field.Names[0], typeValue.Type.String())
		spec.ClientField = &field.Names[0].Name
		spec.Authenticated = authenticated
	}
}

func (g *Generator) parseStructFields(file *ast.File, typeSpec *ast.TypeSpec, structType *ast.StructType, spec *RequestSpec) error {
	typeDef := g.pkg.pkg.TypesInfo.Defs[typeSpec.Name]
	fullTypeName := typeDef.Type().String()

	spec.StructType = typeDef.Type()

	receiverName, ok := g.structTypeReceiverNames[fullTypeName]
	if !ok {
		// use default
		receiverName = strings.ToLower(string(typeSpec.Name.String()[0]))
	}
	spec.ReceiverName = receiverName

	enums := enumIndex{
		names:   g.simpleTypeValueNames,
		strings: g.stringTypeValues,
		ints:    g.intTypeValues,
	}

	// iterate the field list (by syntax)
	for _, field := range structType.Fields.List {
		// each struct field AST could have multiple names in one line
		if len(field.Names) > 1 {
			continue
		}

		g.checkClientInterface(field, spec)

		if field.Tag == nil {
			continue
		}

		name := field.Names[0].Name

		// The field.Type is an ast Type, we can't use that.
		// So we need to find the abstract type information from the types info
		typeValue, ok := g.pkg.pkg.TypesInfo.Types[field.Type]
		if !ok {
			return fmt.Errorf("%s.%s: type info not found", typeSpec.Name.Name, name)
		}

		f, imports, err := buildField(fieldSpec{
			Name: name,
			Type: typeValue.Type,
			Tag:  field.Tag.Value,
			Doc:  field.Doc,
		}, spec.ReceiverName, enums)
		if err != nil {
			return fmt.Errorf("%s: %w", typeSpec.Name.Name, err)
		} else if f == nil {
			log.Debugf("field %s has no param tag, skipping", name)
			continue
		}

		f.File = file

		log.Debugf("found field: %s type: %v", f.Name, f.Type)
		spec.addField(*f, imports)
	}

	return nil
}

func (g *Generator) receiverNameWalker(file *File) func(ast.Node) bool {
	return func(node ast.Node) bool {
		switch decl := node.(type) {
		case *ast.FuncDecl:
			// TODO: should pull this out for the first round parsing, or we might not be able to find the receiver name
			return g.registerReceiverNameOfType(decl)
		}

		return true
	}
}

// stringTypesCollectorWalker collects the string types and values
func (g *Generator) stringTypesCollectorWalker(file *File) func(ast.Node) bool {
	return func(node ast.Node) bool {
		switch decl := node.(type) {
		case *ast.TypeSpec:

			log.Debugf("TypeSpec: name %s type: %+v\n", decl.Name.String(), decl.Type)

			switch dt := decl.Type.(type) {

			case *ast.Ident:
				switch dt.Name {
				case "string", "int", "int8", "int16", "int32", "int64":
					g.simpleTypes[decl.Name.String()] = dt.Name
					log.Debugf("simple type %s = %s", decl.Name.String(), dt.Name)
				}
			}

		case *ast.ValueSpec:
			log.Debugf("ValueSpec: parsing type %+v names: %+v values: %+v\n", decl.Type, decl.Names, decl.Values)
			typeValue, ok := g.pkg.pkg.TypesInfo.Types[decl.Type]
			if !ok {
				log.Debugf("types info %v (%v) not found", decl.Names, decl.Type)
				return false
			}

			// if the raw type is already basic types, skip
			if isBasicType(typeValue.Type) {
				return false
			}

			fullQualifiedTypeName := typeValue.Type.String()
			for _, n := range decl.Names {
				g.simpleTypeValueNames[fullQualifiedTypeName] = append(g.simpleTypeValueNames[fullQualifiedTypeName], Literal(n.String()))
			}
			log.Debugf("simpleTypeValueNames %s = %+v typeValue = %+v", fullQualifiedTypeName, g.simpleTypeValueNames[fullQualifiedTypeName], typeValue)

			if isTypeString(typeValue.Type) {
				for _, v := range decl.Values {
					if basic, ok := v.(*ast.BasicLit); ok {
						g.stringTypeValues[fullQualifiedTypeName] = append(g.stringTypeValues[fullQualifiedTypeName], basic.Value)
					}
				}
				log.Debugf("ValueSpec: type %+v values: %s %+v", decl.Type, fullQualifiedTypeName, g.stringTypeValues[fullQualifiedTypeName])
			} else if isTypeInt(typeValue.Type) {
				for _, v := range decl.Values {
					if basic, ok := v.(*ast.BasicLit); ok {
						ii, err := strconv.ParseInt(basic.Value, 10, 64)
						if err != nil {
							log.WithError(err).Errorf("can not parse int %s", basic.Value)
						} else {
							g.intTypeValues[fullQualifiedTypeName] = append(g.intTypeValues[fullQualifiedTypeName], ii)
						}
					}
				}
				log.Debugf("ValueSpec: type %+v values: %s %+v", decl.Type, fullQualifiedTypeName, g.intTypeValues[fullQualifiedTypeName])
			}

		case *ast.FuncDecl, *ast.FuncType:
			// ignore function blocks
			return false
		}

		return true
	}
}

// requestStructWalker returns an ast node iterator function for iterating the ast nodes
// to find the struct type and parse the fields
func (g *Generator) requestStructWalker(typeName string, file *File, reqSpec *RequestSpec, onError func(error)) func(ast.Node) bool {
	return func(node ast.Node) bool {
		switch decl := node.(type) {
		case *ast.ImportSpec:

		case *ast.GenDecl:
			if decl.Tok != token.TYPE {
				// We only care about const declarations.
				return true
			}

			// find the struct type
			for _, spec := range decl.Specs {
				// see if the statement is declaring a type
				typeSpec, ok := spec.(*ast.TypeSpec)
				if !ok {
					// if not skip
					return true
				}

				// if the type name does not match, we should skip
				if typeSpec.Name.Name != typeName {
					return true
				}

				// if the matched type is not a struct type, we should skip
				structType, ok := typeSpec.Type.(*ast.StructType)
				if !ok {
					onError(fmt.Errorf("type %s is not a struct type", typeName))

					// stop here
					return false
				}

				if err := g.parseStructFields(file.file, typeSpec, structType, reqSpec); err != nil {
					onError(err)
					return false
				}
			}

		default:
			return true
		}

		return true
	}
}

type Profile struct {
	task      string
	startTime time.Time
}

func (p *Profile) stop() {
	du := time.Since(p.startTime)
	log.Debugf("profile: %s: %s", p.task, du)
}

func newProfile(task string) *Profile {
	return &Profile{task: task, startTime: time.Now()}
}

func profile(task string, f func()) {
	p := &Profile{task: task, startTime: time.Now()}
	f()
	p.stop()
}

// collectPackageInfo collects the receiver names and the enum constants of the
// scanned package. It runs once, before any request type is generated.
func (g *Generator) collectPackageInfo() {
	profile("collectPackageInfo", func() {
		for _, file := range g.pkg.files {
			if file.file == nil {
				continue
			}

			ast.Inspect(file.file, g.receiverNameWalker(file))
			ast.Inspect(file.file, g.stringTypesCollectorWalker(file))
		}
	})
}

// generate renders the code of one request type. The imports it needs are
// registered in g.usedImports; the caller writes the import block once for
// all types.
func (g *Generator) generate(typeName string) (*bytes.Buffer, error) {
	p := newProfile(fmt.Sprintf("generate: %v", typeName))
	defer p.stop()

	// collect the fields and types
	spec := &RequestSpec{TypeName: typeName}

	var parseErr error
	onError := func(err error) {
		if parseErr == nil {
			parseErr = err
		}
	}

	profile("requestStructWalker", func() {
		for _, file := range g.pkg.files {
			if file.file == nil {
				continue
			}
			ast.Inspect(file.file, g.requestStructWalker(typeName, file, spec, onError))
		}
	})

	if parseErr != nil {
		return nil, parseErr
	} else if spec.StructType == nil {
		return nil, fmt.Errorf("type %s not found", typeName)
	}

	var extraImports []string
	for pkg := range g.importPackages {
		extraImports = append(extraImports, pkg)
	}

	usedPkgNames := planImports(spec, g.cfg, extraImports)

	log.Debugf("used package names: %+v", usedPkgNames)

	if len(usedPkgNames) > 0 {
		importedPkgs, err := loadPackages(usedPkgNames, nil)
		if err != nil {
			return nil, fmt.Errorf("unable to load imported packages: %w", err)
		}

		for _, pkg := range importedPkgs {
			g.usedImports[pkg.Name] = pkg.Types
		}
	}

	// qf is a function to qualify package names
	// when we generate the code, we need to qualify the package names
	qf := func(other *types.Package) string {
		var pkgTypes = g.pkg.pkg.Types
		var log = log.WithField("template-function", "qualifier")

		if pkgTypes == other {
			log.Debugf("qf: same package object (pointer), no import: %s == %s",
				other.Path(),
				pkgTypes.Path(),
			)
			return "" // same package; unqualified
		}

		if other.Path() == g.currentPackage.PkgPath {
			log.Debugf("qf: same package path (string), no import: %s == %s",
				other.Path(),
				pkgTypes.Path(),
			)
			return ""
		}

		// solve imports
		for _, ip := range pkgTypes.Imports() {
			log.Debugf("qf: checking import %+v == other(%+v)", ip, other)
			// XXX: check Name() too?
			if other.Path() == ip.Path() {
				log.Debugf("qf: found foreign import: importing %s from %s as %s (%#v)",
					other.Path(),
					pkgTypes.Path(),
					ip.Name(), ip)

				log.Debugf("qf: adding used import %s as %s", ip, ip.Name())
				g.usedImports[ip.Name()] = ip
				return ip.Name()
			}
		}

		log.Warnf("importing %s from %s, import not found, using %s", other.Path(), pkgTypes.Path(), other.Name())
		return other.Name()
	}

	// scan imports in the first run and use the qualifier to register the imports
	for _, field := range spec.AllFields() {
		// reference the types that we will use in our template
		types.TypeString(field.ArgType, qf)
	}

	types.TypeString(g.responseType, qf)
	types.TypeString(g.responseDataType, qf)

	var funcMap = templateFuncs(qf)
	var buf bytes.Buffer

	if err := g.generateGlobalVariables(&buf, spec, funcMap); err != nil {
		return nil, err
	}

	if err := g.generateSetters(&buf, spec, funcMap, qf); err != nil {
		return nil, err
	}

	if err := g.generateParameterMethods(&buf, spec, funcMap, qf); err != nil {
		return nil, err
	}

	log.Debugf("apiClientField: %v apiUrl: %v", spec.ClientField, g.cfg.ApiUrl)
	if spec.HasDoMethod(g.cfg) {
		if err := g.generateDoMethod(&buf, spec, funcMap); err != nil {
			return nil, err
		}
	}

	return &buf, nil
}

func (g *Generator) generateGlobalVariables(w io.Writer, spec *RequestSpec, funcMap template.FuncMap) error {
	type limiter struct {
		StructType types.Type
		Rate       rate.Limit
		Burst      int64
	}

	var setterFuncTemplate = template.Must(
		template.New("globalVariable").Funcs(funcMap).Parse(`
{{- if ne .Rate 0.0 }} 
var {{ typeString .StructType }}Limiter = rate.NewLimiter({{ .Rate}}, {{ .Burst }} )
{{- end }}`))

	setterFuncTemplate.Execute(w, limiter{
		StructType: spec.StructType,
		Rate:       g.rateLimiter.Rate,
		Burst:      g.rateLimiter.Burst,
	})

	return nil
}

func (g *Generator) generateDoMethod(w io.Writer, spec *RequestSpec, funcMap template.FuncMap) error {
	var doFuncTemplate = template.Must(
		template.New("do").Funcs(funcMap).Parse(`
{{ $recv := .ReceiverName }}

// GetPath returns the request path of the API
func ({{- .ReceiverName }} * {{- typeString .StructType -}}) GetPath() string {
	return "{{ .ApiUrl }}"
}

// Do generates the request object and send the request object to the API endpoint
func ({{- .ReceiverName }} * {{- typeString .StructType -}}) Do(ctx context.Context) (
{{- if and .ResponseDataType .ResponseDataField -}}
	{{ typeString (toPointer .ResponseDataType) }}
{{- else -}}
	{{ typeString (toPointer .ResponseType) }}
{{- end -}}
	,error) {
	{{- if ne .Rate 0.0 }}
	if err := {{ typeString .StructType }}Limiter.Wait(ctx); err != nil {
		return nil, err
	}
	{{- else if .SharedRateLimiterTypeName }}
	if err := {{ .SharedRateLimiterTypeName }}Limiter.Wait(ctx); err != nil {
		return nil, err
	}
	{{- end }}

    {{ $requestMethod := "NewRequest" }}
    {{- if .ApiAuthenticated -}}
    {{-    $requestMethod = "NewAuthenticatedRequest" }}
    {{- end -}}

{{- if not .HasParameters }}
    // no body params
	var params interface{}
{{- else if and .HasParameters (ne .ApiMethod "GET") }}
	params, err := {{ $recv }}.GetParameters()
	if err != nil {
		return nil, err
	}
{{- else }}
    // empty params for GET operation
	var params interface{}
{{- end }}

{{- if .HasQueryParameters }}
	query, err := {{ $recv }}.GetQueryParameters()
	if err != nil {
		return nil, err
	}
{{- else if and .HasParameters (eq .ApiMethod "GET") }}
	query, err := {{ $recv }}.GetParametersQuery()
	if err != nil {
		return nil, err
	}
{{- else }}
  	query := url.Values{}
{{- end }}


	var apiURL string

	{{- if .DynamicPath }}

	type dynamicPathProvider interface {
		GetDynamicPath() (string, error)
	}

	dpp := dynamicPathProvider({{ $recv }})
	if dPath, err := dpp.GetDynamicPath(); err != nil {
		return nil, err
	} else {
		apiURL = dPath
	}

	{{- else }}

	apiURL = {{ $recv }}.GetPath()

	{{- end }}

	{{- if .HasSlugs }}
	slugs, err := {{ $recv }}.GetSlugsMap()
	if err != nil {
		return nil, err
	}

	apiURL = {{ $recv }}.applySlugsToUrl(apiURL, slugs)
	{{- end }}

	req, err := {{ $recv }}.{{ .ApiClientField }}.{{ $requestMethod }}(ctx, "{{ .ApiMethod }}", apiURL, query, params)
	if err != nil {
		return nil, err
	}

	response, err := {{ $recv }}.{{ .ApiClientField }}.SendRequest(req)
	if err != nil {
		return nil, err
	}

	var apiResponse {{ typeString .ResponseType }}

	type responseUnmarshaler interface {
		Unmarshal(data []byte) error
	}

	if unmarshaler, ok := interface{}(&apiResponse).(responseUnmarshaler) ; ok {
		if err := unmarshaler.Unmarshal(response.Body); err != nil {
			return nil, err
		}	
	} else {
		// The line below checks the content type, however, some API server might not send the correct content type header,
		// Hence, this is commented for backward compatibility
		// response.IsJSON()
		if err := response.DecodeJSON(&apiResponse); err != nil {
			return nil, err
		}
	}

	type responseValidator interface {
		Validate() error
	}

	if validator, ok := interface{}(&apiResponse).(responseValidator) ; ok {
		if err := validator.Validate(); err != nil {
			return nil, err
		}	
	}

{{- if and .ResponseDataType .ResponseDataField }}
	var data {{ typeString .ResponseDataType }}
	if err := json.Unmarshal(apiResponse.{{ .ResponseDataField }}, &data) ; err != nil {
		return nil, err
	}
	return {{ referenceByType .ResponseDataType -}} data, nil
{{- else }}
	return {{ referenceByType .ResponseType -}} apiResponse, nil
{{- end }}
}
`))
	err := doFuncTemplate.Execute(w, struct {
		StructType                     types.Type
		ReceiverName                   string
		ApiClientField                 *string
		ApiMethod                      string
		ApiUrl                         string
		DynamicPath                    bool
		ApiAuthenticated               bool
		ResponseType, ResponseDataType types.Type
		ResponseDataField              string
		HasSlugs                       bool
		HasParameters                  bool
		HasQueryParameters             bool
		Rate                           rate.Limit
		SharedRateLimiterTypeName      string
	}{
		StructType:                spec.StructType,
		ReceiverName:              spec.ReceiverName,
		ApiClientField:            spec.ClientField,
		ApiMethod:                 g.cfg.ApiMethod,
		ApiUrl:                    g.cfg.ApiUrl,
		DynamicPath:               g.cfg.DynamicPath,
		ApiAuthenticated:          spec.Authenticated,
		ResponseType:              g.responseType,
		ResponseDataType:          g.responseDataType,
		ResponseDataField:         g.cfg.ResponseDataField,
		HasSlugs:                  len(spec.Slugs) > 0,
		HasParameters:             len(spec.Fields) > 0,
		HasQueryParameters:        len(spec.QueryFields) > 0,
		Rate:                      g.rateLimiter.Rate,
		SharedRateLimiterTypeName: g.cfg.SharedRateLimiterTypeName,
	})

	return err
}

func (g *Generator) generateParameterMethods(w io.Writer, spec *RequestSpec, funcMap template.FuncMap, qf func(other *types.Package) string) error {
	var err error
	parameterFuncTemplate := template.Must(
		template.New("parameters").Funcs(funcMap).Parse(`
{{ $recv := .ReceiverName }}

{{- define "check-required" }}
// TEMPLATE check-required
{{- if .IsString }}
if len({{ .Name }}) == 0 {
	{{- if .Default }}

	{{ .Name }} = {{ .Default | printf "%q" }}

	{{- else if or (eq .DefaultValuer "uuid()") (eq .DefaultValuer "uuid") }}

	{{ .Name }} = uuid.New().String()

	{{- else if or (eq .DefaultValuer "now()") (eq .DefaultValuer "now") }}

	{{ .Name }} = time.Now().String()

	{{- else if or (eq .DefaultValuer "method()") (eq .DefaultValuer "method") }}

	{{ .Name }} = {{ .ReceiverName }}.GetDefault{{ title .Name }}()

	{{- else if .Required }}
	return nil, fmt.Errorf("{{ .JsonKey }} is required, empty string given")
	{{- end }}
}
{{- else if .IsInt }}

if {{ .Name }} == 0 {
	{{- if .Default }}
	{{ .Name }} = {{ .Default }}

	{{- else if or (eq .DefaultValuer "method()") (eq .DefaultValuer "method") }}
	{{ .Name }} = {{ .ReceiverName }}.GetDefault{{ title .Name }}()

	{{- else if .Required }}
	return nil, fmt.Errorf("{{ .JsonKey }} is required, 0 given")
	{{- end }}
}

{{- else if .IsTime }}

if {{ .Name }}.IsZero() {
	{{- if and .DefaultValuer (or (eq .DefaultValuer "now()") (eq .DefaultValuer "now")) }}

	{{ .Name }} = time.Now()

	{{- else if or (eq .DefaultValuer "method()") (eq .DefaultValuer "method") }}
	{{ .Name }} = {{ .ReceiverName }}.GetDefault{{ title .Name }}()

	{{- else if .Required }}
	return nil, fmt.Errorf("{{ .JsonKey }} is required, 0 given")

	{{- end }}
}

{{- end }}
// END TEMPLATE check-required
{{- end }}

{{- define "check-valid-values" }}
	{{- if .ValidValues }}
	// TEMPLATE check-valid-values
	switch {{ .Name }} {
		case {{ toGoTupleString .ValidValues }}:
			params[ "{{- .JsonKey -}}" ] = {{ .Name }}

		default:
			return nil, fmt.Errorf("{{ .JsonKey }} value %v is invalid", {{ .Name }})

	}
	// END TEMPLATE check-valid-values
	{{- end }}
{{- end }}

{{- define "assign" }}
	// assign parameter of {{ .Name }}
{{- if and .IsTime .IsMillisecondsTime }}
	// convert time.Time to milliseconds time stamp
	params[ "{{- .JsonKey -}}" ] = strconv.FormatInt({{ .Name }}.UnixNano()/int64(time.Millisecond), 10)
{{- else if and .IsTime .IsSecondsTime }}
	// convert time.Time to seconds time stamp
	params[ "{{- .JsonKey -}}" ] = strconv.FormatInt({{ .Name }}.Unix(), 10)
{{- else if and .IsTime .TimeFormat }}
	params[ "{{- .JsonKey -}}" ] = {{ .Name }}.Format("{{- .TimeFormat -}}")
{{- else }}
	{{- if .IsSlice }}
	if len({{ .Name }}) > 0 {
		params[ "{{- .JsonKey -}}" ] = {{ .Name }}
	}
	{{- else }}
	params[ "{{- .JsonKey -}}" ] = {{ .Name }}
	{{- end }}
{{- end -}}
{{- end }}

{{- define "assign-default" }}
	// assign default of {{ .Name }}
	{{- if or (eq .DefaultValuer "now()") (eq .DefaultValuer "now") }}

	{{ .Name }} := time.Now()
	{{ template "assign" . }}

	{{- else if or (eq .DefaultValuer "uuid()") (eq .DefaultValuer "uuid") }}

	{{ .Name }} := uuid.New().String()
	{{ template "assign" . }}

	{{- else if or (eq .DefaultValuer "method()") (eq .DefaultValuer "method") }}

	{{ .Name }} := {{ .ReceiverName }}.GetDefault{{ title .Name }}()
	{{- template "assign" . }}

	{{- else if .Default }}
		{{- if .IsInt }}
			{{ .Name }} := {{ .Default }}
		{{- else if .IsString }}
			{{ .Name }} := {{ .Default | printf "%q" }}
		{{- end }}
		{{- template "assign" . }}
	{{- end }}
{{- end }}

// GetQueryParameters builds and checks the query parameters and returns url.Values
func ({{- $recv }} * {{- typeString .StructType -}} ) GetQueryParameters() (url.Values, error) {
	var params = map[string]interface{}{}

{{- range .QueryFields }}
	// check {{ .Name }} field -> json key {{ .JsonKey }}
{{- if .Optional }}
	if {{ $recv }}.{{ .Name }} != nil {
		{{ .Name }} := *{{- $recv }}.{{ .Name }}

		{{ template "check-required" . }}

		{{ template "check-valid-values" . }}

		{{ template "assign" . }}
	} else {
		{{- if .DefaultValuer }}
			{{- template "assign-default" . }}
		{{- else if .Default }}
			{{- if .IsInt }}
			{{ .Name }} := {{ .Default }}
			{{- else if .IsString }}
			{{ .Name }} := {{ .Default | printf "%q" }}
			{{- end }}
		    {{ template "assign" . }}
		{{- end }}
	}

{{- else }}
	{{ .Name }} := {{- $recv }}.{{ .Name }}

	{{ template "check-required" . }}

	{{ template "check-valid-values" . }}

	{{ template "assign" . }}
{{- end }}

{{- end }}

	query := url.Values{}
	for _k, _v := range params {
		if {{ $recv }}.isVarSlice(_v) {
			{{ $recv }}.iterateSlice(_v, func(it interface{}) {
				query.Add(_k + "[]", fmt.Sprintf("%v", it))
			})
		} else {
			query.Add(_k, fmt.Sprintf("%v", _v))
		}
	}

	return query, nil
}


// GetParameters builds and checks the parameters and return the result in a map object
func ({{- $recv }} * {{- typeString .StructType -}} ) GetParameters() (map[string]interface{}, error) {
	var params = map[string]interface{}{}

{{- range .Fields }}
	// check {{ .Name }} field -> json key {{ .JsonKey }}

{{- if .Optional }}
	if {{ $recv }}.{{ .Name }} != nil {
		{{ .Name }} := *{{- $recv }}.{{ .Name }}

		{{ template "check-required" . }}

		{{ template "check-valid-values" . }}

		{{ template "assign" . }}
	} else {
		{{- if .DefaultValuer }}
			{{- template "assign-default" . }}
		{{- else if .Default }}
			{{- if .IsInt }}
			{{ .Name }} := {{ .Default }}
			{{- else if .IsString }}
			{{ .Name }} := {{ .Default | printf "%q" }}
			{{- end }}
			{{ template "assign" . }}
		{{- end }}
	}

{{- else }}
	{{ .Name }} := {{- $recv }}.{{ .Name }}

	{{ template "check-required" . }}

	{{ template "check-valid-values" . }}

	{{ template "assign" . }}
{{- end }}
{{- end }}

	return params, nil
}

// GetParametersQuery converts the parameters from GetParameters into the url.Values format
func ({{- $recv }} * {{- typeString .StructType -}} ) GetParametersQuery() (url.Values, error) {
	query := url.Values{}

	params, err := {{ $recv }}.GetParameters()
	if err != nil {
		return query, err
	}

	for _k, _v := range params {
		if {{ $recv }}.isVarSlice(_v) {
			{{ $recv }}.iterateSlice(_v, func(it interface{}) {
				query.Add(_k + "[]", fmt.Sprintf("%v", it))
			})
		} else {
			query.Add(_k, fmt.Sprintf("%v", _v))
		}
	}

	return query, nil
}

// GetParametersJSON converts the parameters from GetParameters into the JSON format
func ({{- $recv }} *{{ typeString .StructType -}} ) GetParametersJSON() ([]byte, error) {
	params, err := {{ $recv }}.GetParameters()
	if err != nil {
		return nil, err
	}

	return json.Marshal(params)
}

// GetSlugParameters builds and checks the slug parameters and return the result in a map object
func ({{- $recv }} * {{- typeString .StructType -}} ) GetSlugParameters() (map[string]interface{}, error) {
	var params = map[string]interface{}{}

{{- range .Slugs }}
	// check {{ .Name }} field -> json key {{ .JsonKey }}
{{- if .Optional }}
	if {{ $recv }}.{{ .Name }} != nil {
		{{ .Name }} := *{{- $recv }}.{{ .Name }}

		{{ template "check-required" . }}

		{{ template "check-valid-values" . }}

		{{ template "assign" . }}

	} else {
		{{- if or .DefaultValuer .Default }}
			{{ template "assign-default" . }}
		{{- end }}
	}
{{- else }}
	{{ .Name }} := {{- $recv }}.{{ .Name }}

	{{ template "check-required" . }}

	{{ template "check-valid-values" . }}

	{{ template "assign" . }}
{{- end }}
{{- end }}

	return params, nil
}

var {{ typeString .StructType }}SlugReCache sync.Map

{{- $slugReCache := print (typeString .StructType) "SlugReCache" }}

func ({{- $recv }} * {{- typeString .StructType -}} ) applySlugsToUrl(url string, slugs map[string]string) string {
	for _k, _v := range slugs {
		var needleRE *regexp.Regexp

		if cached, ok := {{ $slugReCache }}.Load(_k) ; ok {
			needleRE = cached.(*regexp.Regexp)
		} else {
			needleRE = regexp.MustCompile(":" + _k + "\\b")
			{{ $slugReCache }}.Store(_k, needleRE)
		}

		url = needleRE.ReplaceAllString(url, _v)
	}

	return url
}

func ({{- $recv }} * {{- typeString .StructType -}} ) iterateSlice(slice interface{}, _f func(it interface{})) {
	sliceValue := reflect.ValueOf(slice)
	for _i := 0; _i < sliceValue.Len(); _i++ {
		it := sliceValue.Index(_i).Interface() 
		_f(it)
	}
}

func ({{- $recv }} * {{- typeString .StructType -}} ) isVarSlice(_v interface{}) bool {
	rt := reflect.TypeOf(_v)
	switch rt.Kind() {
        case reflect.Slice:
			return true
	}
	return false
}


func ({{- $recv }} * {{- typeString .StructType -}} ) GetSlugsMap() (map[string]string, error) {
	slugs := map[string]string{}
	params, err := {{ $recv }}.GetSlugParameters()
	if err != nil {
		return slugs, nil
	}

	for _k, _v := range params {
		slugs[_k] = fmt.Sprintf("%v", _v)
	}

	return slugs, nil
}


`))

	err = parameterFuncTemplate.Execute(w, struct {
		StructType                 types.Type
		ReceiverName               string
		QueryFields, Fields, Slugs []Field
		Qualifier                  types.Qualifier
	}{
		StructType:   spec.StructType,
		ReceiverName: spec.ReceiverName,
		Fields:       spec.Fields,
		QueryFields:  spec.QueryFields,
		Slugs:        spec.Slugs,
		Qualifier:    qf,
	})
	if err != nil {
		return err
	}

	return err
}

func (g *Generator) generateSetters(w io.Writer, spec *RequestSpec, funcMap template.FuncMap, qf func(other *types.Package) string) error {
	type accessorTemplateArgs struct {
		StructType   types.Type
		ReceiverName string
		Field        Field
		Qualifier    types.Qualifier
	}

	var setterFuncTemplate = template.Must(
		template.New("accessor").Funcs(funcMap).Parse(`
/*
 * {{.Field.SetterName}} sets {{ trim .Field.DocComment.Text }}
 */
func ({{- .ReceiverName }} * {{- typeString .StructType -}} ) {{ .Field.SetterName }}( {{- .Field.Name }} {{ typeString .Field.ArgType -}} ) * {{- typeString .StructType }} {
	{{ .ReceiverName }}.{{ .Field.Name }} = {{ if .Field.Optional -}} & {{- end -}} {{ .Field.Name }}
	return {{ .ReceiverName }}
}

{{- if .Field.IsSlice }}

func ({{- .ReceiverName }} * {{- typeString .StructType -}} ) {{ .Field.AdderName }}( {{- .Field.Name }} ...{{ typeString .Field.ArgElemType -}} ) * {{- typeString .StructType }} {
	{{ .ReceiverName }}.{{ .Field.Name }} = append({{ .ReceiverName }}.{{ .Field.Name }}, {{ .Field.Name }}...)
	return {{ .ReceiverName }}
}

{{- end }}

`))
	for _, field := range spec.AllFields() {
		err := setterFuncTemplate.Execute(w, accessorTemplateArgs{
			Field:        field,
			Qualifier:    qf,
			StructType:   spec.StructType,
			ReceiverName: spec.ReceiverName,
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func main() {
	cfg, err := parseConfig(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	} else if errors.Is(err, errUsage) {
		os.Exit(2)
	} else if err != nil {
		log.Fatal(err)
	}

	if cfg.Version {
		fmt.Printf("requestgen %s\n", buildVersion())
		return
	}

	if cfg.Debug {
		log.SetLevel(log.DebugLevel)
	}

	log.Debugf("args: %q", os.Args)

	src, dir, err := generateSource(cfg)
	if err != nil {
		log.Fatalf("requestgen: %v", err)
	}

	if cfg.Stdout {
		_, err = fmt.Fprint(os.Stdout, string(src))
	} else {
		// Write to file.
		outputName := cfg.Output
		if outputName == "" {
			outputName = outputFileName(dir, cfg.TypeNames[0])
		}
		err = os.WriteFile(outputName, src, 0644) //nolint:gosec // generated source files should be world-readable
	}

	if err != nil {
		log.Fatalf("writing output: %s", err)
	}
}

// generateSource loads the package selected by cfg, generates the code of
// every requested type and returns the formatted source, together with the
// directory the output file goes to by default.
func generateSource(cfg *Config) (src []byte, dir string, err error) {
	args := cfg.Patterns

	// We accept either one directory or a list of files. Which do we have?
	if len(args) == 1 && isDirectory(args[0]) {
		dir = args[0]
	} else {
		if len(cfg.BuildTags) != 0 {
			return nil, "", errors.New("-tags option applies only to directories, not when files are specified")
		}
		dir = filepath.Dir(args[0])
	}

	g := Generator{
		cfg:                     cfg,
		structTypeReceiverNames: map[string]string{},
		importPackages:          map[string]struct{}{},
		usedImports:             map[string]*types.Package{},
		simpleTypes:             make(map[string]string),
		simpleTypeValueNames:    make(map[string][]Literal),
		stringTypeValues:        make(map[string][]string),
		intTypeValues:           make(map[string][]int64),
	}
	g.rateLimiter.Rate = cfg.RateLimit
	g.rateLimiter.Burst = cfg.RateBurst

	pkgs, err := loadPackages(args, cfg.BuildTags)
	if err != nil {
		return nil, "", err
	}

	if len(pkgs) != 1 {
		return nil, "", fmt.Errorf("%d packages found, expected 1", len(pkgs))
	}

	g.currentPackage = pkgs[0]
	g.addPackage(pkgs[0])

	g.responseType, err = g.resolveTypeSelector(cfg.ResponseTypeSel, pkgs)
	if err != nil {
		return nil, "", fmt.Errorf("-responseType: %w", err)
	}

	g.responseDataType, err = g.resolveTypeSelector(cfg.ResponseDataTypeSel, pkgs)
	if err != nil {
		return nil, "", fmt.Errorf("-responseDataType: %w", err)
	}

	g.collectPackageInfo()

	var bodies []*bytes.Buffer
	for _, typeName := range cfg.TypeNames {
		body, err := g.generate(typeName)
		if err != nil {
			return nil, "", err
		}
		bodies = append(bodies, body)
	}

	var out bytes.Buffer
	writeFileHeader(&out, cfg.CommandLine, g.pkg.name, importPaths(g.usedImports))
	for _, body := range bodies {
		out.Write(body.Bytes())
	}

	// Format the output.
	return formatBuffer(out), dir, nil
}

// resolveTypeSelector resolves a -responseType / -responseDataType selector
// to a type and registers the import of its package. An empty selector
// resolves to nil, and "interface{}" to the empty interface.
func (g *Generator) resolveTypeSelector(sel string, pkgs []*packages.Package) (types.Type, error) {
	switch sel {
	case "":
		return nil, nil
	case "interface{}":
		return types.NewInterfaceType(nil, nil), nil
	}

	o, ts, err := parseTypeSelector(sel, pkgs)
	if err != nil {
		return nil, err
	}

	log.Debugf("type selector %s: %+v", sel, ts)

	if g.currentPackage.PkgPath != o.Pkg().Path() {
		g.importPackage(o.Pkg().Path())
	}

	if ts.IsSlice {
		return types.NewSlice(o.Type()), nil
	}

	return o.Type(), nil
}

func locateObject(ts *requestgen.TypeSelector, selectedPkgs []*packages.Package) (types.Object, error) {
	log.Debugf("locating object: %#v", ts)

	var packages []*packages.Package
	if len(selectedPkgs) > 0 && (ts.Package == "." || ts.Package == selectedPkgs[0].PkgPath) {
		packages = selectedPkgs
	} else {
		var err error
		packages, err = loadPackages([]string{ts.Package}, []string{})
		if err != nil {
			return nil, err
		}
	}

	if len(packages) == 0 {
		return nil, fmt.Errorf("failed to load pacakges via the given type selector %+v", ts)
	}

	log.Debugf("loaded %d packages", len(packages))

	for _, pkg := range packages {
		log.Debugf("package %s (%s): %d defs", pkg.Name, pkg.PkgPath, len(pkg.TypesInfo.Defs))

		for ident, obj := range pkg.TypesInfo.Defs {
			if ident.Name != ts.Member {
				continue
			}

			log.Debugf("ident %s matches type selector member %s", ident.Name, ts.Member)

			log.Debugf("comparing package path %v == %v", obj.Pkg().Path(), ts.Package)
			if obj.Pkg().Path() == ts.Package {
				log.Debugf("package path matched")

				switch t := obj.Type().(type) {

				case *types.Named:
					log.Debugf("found named type: %+v", t)
					log.Debugf("found response type def: %+v -> %+v type:%+v import:%s", ident.Name, obj, obj.Type(), obj.Pkg().Path())
					return obj, nil

				case *types.Alias:
					log.Debugf("found alias type: %+v", t)
					return obj, nil

				case *types.Struct:
					log.Infof("found struct type: %+v", t)
					log.Debugf("found response type def: %+v -> %+v type:%+v import:%s", ident.Name, obj, obj.Type(), obj.Pkg().Path())
					return obj, nil

				default:
					log.Warnf("object type %T of %v is unexpected", t, t)
					continue
					// return nil, fmt.Errorf("can not parse type selector %v, unexpected type: %T %+v", ts, t, t)
				}
			}
		}

	}

	return nil, fmt.Errorf("can not find type matches the type selector %+v in the packages %+v", ts, packages)
}

func parseTypeSelector(sel string, selectedPkgs []*packages.Package) (types.Object, *requestgen.TypeSelector, error) {
	log.Debugf("parsing type selector: %s", sel)

	ts, err := requestgen.ParseTypeSelector(sel)
	if err != nil {
		return nil, nil, err
	}

	log.Debugf("parsed type selector: %#v", ts)

	if ts.Package == "." {
		ts.Package = selectedPkgs[0].PkgPath
	}

	o, err := locateObject(ts, selectedPkgs)
	if err != nil {
		return nil, ts, err
	}

	return o, ts, nil
}

func loadPackages(patterns []string, tags []string) ([]*packages.Package, error) {
	p := newProfile(fmt.Sprintf("loadPackages: %v", patterns))
	defer p.stop()

	cfg := &packages.Config{
		Mode: packages.NeedName |
			packages.NeedFiles |
			packages.NeedImports |
			packages.NeedTypes |
			packages.NeedSyntax |
			packages.NeedTypesInfo |
			packages.NeedModule |
			packages.NeedDeps,
		Tests: false,
	}

	if log.IsLevelEnabled(log.DebugLevel) {
		cfg.Logf = log.Debugf
	}
	if len(tags) > 0 {
		cfg.BuildFlags = []string{fmt.Sprintf("-tags=%s", strings.Join(tags, " "))}
	}

	log.Debugf("loading packages: %+v", patterns)

	pkgs, err := packages.Load(cfg, patterns...)
	if err != nil {
		return nil, err
	}

	if len(pkgs) > 0 {
		log.Debugf("loaded package: %s (pkgPath %s) -> %#v", pkgs[0].Name, pkgs[0].PkgPath, pkgs[0])
	}

	return pkgs, nil
}

// parseTimeFormat returns the Go time format constant for a given string.
func parseTimeFormat(format string) string {
	// only support known formats
	switch format {
	case "ANSIC":
		return time.ANSIC
	case "RFC1123":
		return time.RFC1123
	case "RFC3339":
		return time.RFC3339
	case "RFC3339Nano":
		return time.RFC3339Nano
	case "RFC850":
		return time.RFC850
	case "RFC822":
		return time.RFC822
	case "RubyDate":
		return time.RubyDate
	default:
		return format // fallback to original value
	}
}
