package main

import (
	"bytes"
	"errors"
	"flag"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"golang.org/x/time/rate"
)

func Test_parseConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		args := []string{"-type", "PlaceOrderRequest"}
		cfg, err := parseConfig(args, &bytes.Buffer{})
		assert.NoError(t, err)
		assert.Equal(t, []string{"PlaceOrderRequest"}, cfg.TypeNames)
		assert.Equal(t, "GET", cfg.ApiMethod)
		assert.Equal(t, "interface{}", cfg.ResponseTypeSel)
		assert.Equal(t, []string{"."}, cfg.Patterns)
		assert.Equal(t, args, cfg.CommandLine)
		assert.Nil(t, cfg.BuildTags)
		assert.Equal(t, rate.Limit(0), cfg.RateLimit)
		assert.False(t, cfg.HasDoMethod())
	})

	t.Run("all flags", func(t *testing.T) {
		cfg, err := parseConfig([]string{
			"-debug",
			"-tags", "a,b",
			"-type", "A,B",
			"-method", "POST",
			"-url", "/api/v1/orders",
			"-responseType", ".Response",
			"-responseDataField", "Data",
			"-responseDataType", "[]Order",
			"-rateLimiter", "3+2/1s",
			"-stdout",
			"-output", "out.go",
			"./example/api",
		}, &bytes.Buffer{})
		assert.NoError(t, err)
		assert.True(t, cfg.Debug)
		assert.Equal(t, []string{"a", "b"}, cfg.BuildTags)
		assert.Equal(t, []string{"A", "B"}, cfg.TypeNames)
		assert.Equal(t, "POST", cfg.ApiMethod)
		assert.Equal(t, "/api/v1/orders", cfg.ApiUrl)
		assert.Equal(t, ".Response", cfg.ResponseTypeSel)
		assert.Equal(t, "Data", cfg.ResponseDataField)
		assert.Equal(t, "[]Order", cfg.ResponseDataTypeSel)
		assert.Equal(t, rate.Every(500*time.Millisecond), cfg.RateLimit)
		assert.Equal(t, int64(3), cfg.RateBurst)
		assert.True(t, cfg.Stdout)
		assert.Equal(t, "out.go", cfg.Output)
		assert.Equal(t, []string{"./example/api"}, cfg.Patterns)
		assert.True(t, cfg.HasDoMethod())
	})

	t.Run("dynamic path enables Do", func(t *testing.T) {
		cfg, err := parseConfig([]string{"-type", "A", "-dynamicPath"}, &bytes.Buffer{})
		assert.NoError(t, err)
		assert.True(t, cfg.HasDoMethod())
	})

	t.Run("missing type", func(t *testing.T) {
		stderr := &bytes.Buffer{}
		_, err := parseConfig([]string{"-url", "/x"}, stderr)
		assert.True(t, errors.Is(err, errUsage), "got %v", err)
		assert.Contains(t, stderr.String(), "-type")
	})

	t.Run("help", func(t *testing.T) {
		_, err := parseConfig([]string{"-h"}, &bytes.Buffer{})
		assert.True(t, errors.Is(err, flag.ErrHelp), "got %v", err)
	})

	t.Run("unknown flag", func(t *testing.T) {
		_, err := parseConfig([]string{"-type", "A", "-nope"}, &bytes.Buffer{})
		assert.True(t, errors.Is(err, errUsage), "got %v", err)
	})

	t.Run("rate limiters are exclusive", func(t *testing.T) {
		_, err := parseConfig([]string{"-type", "A", "-rateLimiter", "1+1/1s", "-sharedRateLimiterTypeName", "B"}, &bytes.Buffer{})
		assert.Error(t, err)
	})

	t.Run("invalid rate limiter", func(t *testing.T) {
		_, err := parseConfig([]string{"-type", "A", "-rateLimiter", "fast"}, &bytes.Buffer{})
		assert.Error(t, err)
		assert.False(t, errors.Is(err, errUsage))
	})
}
