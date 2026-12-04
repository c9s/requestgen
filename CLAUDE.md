# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

`requestgen` is a Go code generator. You annotate an HTTP request struct with `//go:generate requestgen ...` and field tags. It writes `<type>_requestgen.go` next to the struct, with chained setters, parameter builders and a `Do(ctx)` method. The root package (`github.com/c9s/requestgen`) is the small runtime library that the generated code imports.

## Commands

```shell
go build ./...
go test ./...                                   # all tests
go test ./cmd/requestgen -run Test_rateLimiterRegex   # single test
go test ./cmd/requestgen -run TestGolden -update      # rewrite golden files after an intended template change
go test -short -count 3 -race ./...             # what CI runs (-short skips TestGolden)
go test -run TestGolden ./cmd/requestgen          # CI runs the golden tests once, separately
golangci-lint run                               # config in .golangci.yml (golangci-lint v2)

# Regenerate the example request files (they are committed; CI fails when they differ from the generator's output)
go generate ./example/...

# Run the generator by hand against a package
go run ./cmd/requestgen -type PlaceOrderRequest -method GET -url "/api/v1/bullet" -debug ./example/api

# Smoke test: regenerates example/api with several flag combinations and compiles/tests each.
# It overwrites committed example files; run go generate ./example/... afterwards.
./test.sh
```

If you change the templates or the parsing in `cmd/requestgen`, run `go test ./...`. `TestGolden` (`cmd/requestgen/golden_test.go`) generates code for every example in-process, running each case from the directory `go generate` would use, and compares the result with `cmd/requestgen/testdata/golden/*.go.golden`. If the change to the output is intended, rerun with `-update` and review the golden diff. Then regenerate the examples with `go generate ./example/...`. The `example/api` and `example/multitype` packages are integration tests for the generated code. Their `*_test.go` files use `mock_transport.go` to exercise the generated `Do()` methods.

## Architecture

**Runtime library (repo root)**
- `client.go`: the `APIClient` interface (`NewRequest` and `SendRequest`), `AuthenticatedRequestBuilder` (`NewAuthenticatedRequest`), `AuthenticatedAPIClient`, a default `BaseAPIClient` implementation, and `ErrResponse`, which is returned on non-2xx responses.
- `response.go`: `Response` wraps `http.Response` with the body already read.
- `parseref.go`: `TypeSelector` parsing for flags such as `-responseType '"./example/api".Response'`, `.Response`, `[]Order` and `"net/url".X`. It loads packages with `golang.org/x/tools/go/packages` to resolve import paths.

**Generator (`cmd/requestgen`)**: almost all of the logic lives in `main.go`.
- `main()` parses the flags, loads the target packages (`loadPackages`) and resolves the response type selectors. It then calls `Generator.generate(typeName)` for each `-type`.
- `generate` walks the package AST. It finds the struct (`requestStructWalker`), the receiver name used by existing methods (`receiverNameWalker`) and string-typed constants for `validValues` (`stringTypesCollectorWalker`). `parseStructFields` turns each field into a `Field` (see `field.go`).
- The code is emitted from `text/template` strings embedded in `main.go`: `generateGlobalVariables` (rate limiters), `generateSetters`, `generateParameterMethods` (`GetQueryParameters`, `GetParameters`, `GetParametersQuery`, `GetParametersJSON`, `GetSlugParameters`, `GetSlugsMap`, and so on) and `generateDoMethod`. Template helpers are in `tmplfuncs.go`, and type helpers are in `typeutils.go`. The output is passed through `format.Source` (`utils.go`) before it is written.
- `Do()` is generated only when the struct has a `client` field of type `requestgen.APIClient` or `requestgen.AuthenticatedAPIClient`. The authenticated variant calls `NewAuthenticatedRequest`.

**Field tags parsed by the generator**
- `param:"name,opts"`: the options are `required`, `query` (put in the URL query), `slug` (substituted into `:name` in the URL path), `omitempty`, `milliseconds` / `seconds` (for `time.Time`).
- `validValues:"a,b"`, `defaultValuer:"now()|uuid()|method()|<const>"`, `timeFormat:"..."`.
- A pointer field means the parameter is optional.

**Hooks in the generated `Do()` that the user can opt into**
- If the response type implements `Unmarshal([]byte) error`, it is used in place of `json.Unmarshal`.
- If the response type implements `Validate() error`, it is called after decoding.
- `-responseDataField` + `-responseDataType`: the response wrapper's field (a `json.RawMessage`) is decoded into the data type, which `Do()` returns.
- `-dynamicPath`: the request type must implement `GetDynamicPath() (string, error)`.
- `-rateLimiter "burst+N/duration"` creates a package-level `<Type>Limiter`. `-sharedRateLimiterTypeName X` reuses `XLimiter`.

## Notes

- Generated files end in `_requestgen.go`. CI removes them from coverage, and the linters treat them as generated.
- In `//go:generate` lines, the examples call the generator through `go run ../../cmd/requestgen` (a relative path), so they always use the local source rather than an installed binary.

## Releasing

Releases are drafted by [Release Drafter](https://github.com/release-drafter/release-drafter). Configuration is in `.github/release-drafter.yml`.

- `autolabeler.yml` labels each pull request from its title prefix. `FEATURE:` gets `feature` (a minor bump). `FIX:`, `IMPROVE:`, `REFACTOR:` and `CI:` get `fix`, `improvement`, `refactor` and `maintenance` (patch bumps). Pull requests from forks are skipped (their token is read-only) and need labels by hand. Add the `minor` label to a pull request that changes behavior without adding a feature, and `skip-changelog` to leave a pull request out of the notes.
- `release-drafter.yml` updates the draft of the next release on every push to `main`.
- To release, review the draft on the GitHub Releases page and publish it. Publishing creates the `vX.Y.Z` tag, so don't push tags by hand. Major versions are never resolved automatically, because a v2 needs the module path `github.com/c9s/requestgen/v2`.
- `release.yml` runs when a release is published. It tests the tagged commit, fetches the version through proxy.golang.org, and checks that `go install github.com/c9s/requestgen/cmd/requestgen@<tag>` reports `requestgen <tag>` for `-version`. Releases published with the workflow `GITHUB_TOKEN` don't trigger it.
- `requestgen -version` reads the version from the binary's build info (`cmd/requestgen/version.go`). A `go run` build reports `(devel)`. Don't put the version in generated code, because every release would then change all generated files and the golden files.
