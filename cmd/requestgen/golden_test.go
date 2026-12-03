package main

import (
	"bytes"
	"flag"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Run `go test ./cmd/requestgen -run TestGolden -update` to rewrite the golden
// files after an intended change to the generated code, then review the diff.
var updateGolden = flag.Bool("update", false, "update the golden files in testdata/golden")

// goldenCases mirror the go:generate directives of the example packages
// (run from the package directory, like go generate does) and the flag
// combinations exercised by test.sh (run from the repository root).
// dir is relative to the repository root.
var goldenCases = []struct {
	name string
	dir  string
	args []string
}{
	{
		name: "place_order_request",
		dir:  "example/api",
		args: []string{"-type", "PlaceOrderRequest", "-responseType", ".Response", "-responseDataField", "Data", "-responseDataType", ".Order"},
	},
	{
		name: "place_order_request_with_url",
		dir:  "example/api",
		args: []string{"-type", "PlaceOrderRequest", "-method", "GET", "-url", "/api/v1/bullet", "-responseType", ".Response", "-responseDataField", "Data", "-responseDataType", ".Order", "."},
	},
	{
		name: "place_order_request_package_selector",
		dir:  ".",
		args: []string{"-type", "PlaceOrderRequest", "-method", "GET", "-url", "/api/v1/bullet", "-responseType", `"./example/api".Response`, "-responseDataField", "Data", "-responseDataType", `"./example/api".Order`, "./example/api"},
	},
	{
		name: "place_order_request_interface_response",
		dir:  ".",
		args: []string{"-type", "PlaceOrderRequest", "-method", "GET", "-url", "/api/v1/bullet", "-responseType", "interface{}", "./example/api"},
	},
	{
		name: "query_order_request",
		dir:  "example/api",
		args: []string{"-type", "QueryOrderRequest", "-responseType", ".Response", "-responseDataField", "Data", "-responseDataType", "[]Order"},
	},
	{
		name: "no_param_request",
		dir:  "example/api",
		args: []string{"-type", "NoParamRequest", "-url", "/v1/bullet", "-method", "GET"},
	},
	{
		name: "custom_response_unmarshaler_request",
		dir:  "example/api",
		args: []string{"-type", "CustomResponseUnmarshalerRequest", "-url", "/v1/bullet", "-method", "GET", "-responseType", ".CustomUnmarshalerResponse"},
	},
	{
		name: "v1_dynamic_path_request_rate_limiter",
		dir:  "example/api/v1",
		args: []string{"-method", "GET", "-dynamicPath", "-type", "DynamicPathRequest", "-responseType", "NoParamResponse", "-rateLimiter", "5+10/2s"},
	},
	{
		name: "v1_no_param_request_shared_rate_limiter",
		dir:  "example/api/v1",
		args: []string{"-method", "GET", "-url", "/v1/bullet", "-type", "NoParamRequest", "-responseType", "NoParamResponse", "-sharedRateLimiterTypeName", "DynamicPathRequest"},
	},
	{
		name: "v1_response_validator_request",
		dir:  "example/api/v1",
		args: []string{"-method", "GET", "-url", "/v1/bullet", "-type", "ResponseValidatorRequest", "-responseType", "ResponseValidator"},
	},
	{
		name: "multitype",
		dir:  "example/multitype",
		args: []string{"-type", "ARequest,BRequest,CRequest,DRequest", "-url", "/x"},
	},
}

func TestGolden(t *testing.T) {
	if testing.Short() {
		t.Skip("golden tests load packages; skipped in -short mode")
	}

	// go test runs in this package directory; resolve paths before t.Chdir
	pkgDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	repoRoot := filepath.Join(pkgDir, "..", "..")

	for _, tt := range goldenCases {
		t.Run(tt.name, func(t *testing.T) {
			// type selectors such as .Response are resolved against the working directory
			t.Chdir(filepath.Join(repoRoot, tt.dir))

			cfg, err := parseConfig(tt.args, io.Discard)
			if !assert.NoError(t, err) {
				return
			}

			src, _, err := generateSource(cfg)
			if !assert.NoError(t, err) {
				return
			}

			// formatBuffer returns the unformatted source when it is not valid Go,
			// so check that the output parses.
			_, err = parser.ParseFile(token.NewFileSet(), tt.name+".go", src, parser.AllErrors)
			assert.NoError(t, err, "generated code is not valid Go")

			goldenFile := filepath.Join(pkgDir, "testdata", "golden", tt.name+".go.golden")
			if *updateGolden {
				assert.NoError(t, os.MkdirAll(filepath.Dir(goldenFile), 0o755))
				assert.NoError(t, os.WriteFile(goldenFile, src, 0o600))
				return
			}

			want, err := os.ReadFile(goldenFile)
			if !assert.NoError(t, err, "missing golden file; run go test -run TestGolden -update") {
				return
			}

			if !bytes.Equal(want, src) {
				// assert.Equal on strings prints a line diff
				assert.Equal(t, string(want), string(src), "generated code differs from %s; if intended, rerun with -update", goldenFile)
			}
		})
	}
}
