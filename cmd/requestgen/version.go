package main

import (
	"runtime/debug"
)

// develVersion is reported by builds that carry no module version, such as
// go run ./cmd/requestgen inside this repository.
const develVersion = "(devel)"

// formatVersion returns the version requestgen was built from. A binary
// installed with go install github.com/c9s/requestgen/cmd/requestgen@v1.8.0
// reports v1.8.0. go build in a git checkout reports the pseudo-version the go
// command stamps from the VCS state.
func formatVersion(info *debug.BuildInfo) string {
	if info == nil || info.Main.Version == "" {
		return develVersion
	}

	return info.Main.Version
}

// buildVersion returns the version of the running binary.
func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return develVersion
	}

	return formatVersion(info)
}
