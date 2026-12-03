package main

import (
	"bytes"
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
)

func Test_formatVersion(t *testing.T) {
	assert.Equal(t, "(devel)", formatVersion(nil))
	assert.Equal(t, "(devel)", formatVersion(&debug.BuildInfo{}))
	assert.Equal(t, "(devel)", formatVersion(&debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}))
	assert.Equal(t, "v1.8.0", formatVersion(&debug.BuildInfo{Main: debug.Module{Path: "github.com/c9s/requestgen", Version: "v1.8.0"}}))
	assert.Equal(t, "v1.8.1-0.20261203040000-abcdef123456+dirty",
		formatVersion(&debug.BuildInfo{Main: debug.Module{Version: "v1.8.1-0.20261203040000-abcdef123456+dirty"}}))
}

func Test_buildVersion(t *testing.T) {
	// test binaries carry build info; the exact version depends on how they were built
	assert.NotEmpty(t, buildVersion())
}

func Test_parseConfig_version(t *testing.T) {
	t.Run("version alone", func(t *testing.T) {
		cfg, err := parseConfig([]string{"-version"}, &bytes.Buffer{})
		assert.NoError(t, err)
		if assert.NotNil(t, cfg) {
			assert.True(t, cfg.Version)
			assert.Empty(t, cfg.TypeNames)
		}
	})

	t.Run("version wins over other flags", func(t *testing.T) {
		cfg, err := parseConfig([]string{"-version", "-type", "A", "-url", "/x"}, &bytes.Buffer{})
		assert.NoError(t, err)
		if assert.NotNil(t, cfg) {
			assert.True(t, cfg.Version)
		}
	})
}
