package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"golang.org/x/time/rate"
)

// errUsage marks command line errors that have already been reported to
// stderr together with the usage text.
var errUsage = errors.New("usage error")

// Config is the parsed command line of requestgen.
type Config struct {
	Debug bool

	// Version means print the version and exit; no other flag is required.
	Version bool

	// BuildTags are the build tags applied when loading packages.
	BuildTags []string

	// TypeNames are the request struct types to generate code for.
	TypeNames []string

	// ApiMethod and ApiUrl describe the endpoint used by the generated Do() method.
	ApiMethod   string
	ApiUrl      string
	DynamicPath bool

	// ParameterType is accepted for compatibility; it is not used by the generator.
	ParameterType string

	// ResponseTypeSel and ResponseDataTypeSel are type selectors such as
	// ".Response" or "\"./example/api\".Order".
	ResponseTypeSel     string
	ResponseDataTypeSel string
	ResponseDataField   string

	// RateLimit and RateBurst come from -rateLimiter; RateLimit is 0 when it is not set.
	RateLimit rate.Limit
	RateBurst int64

	SharedRateLimiterTypeName string

	Stdout bool
	Output string

	// Patterns are the positional arguments: one directory or a list of files.
	// Defaults to the current directory.
	Patterns []string

	// CommandLine is the argument list as given, recorded in the generated file header.
	CommandLine []string
}

// HasDoMethod reports whether the configuration provides enough endpoint
// information to generate a Do() method.
func (c *Config) HasDoMethod() bool {
	return c.ApiUrl != "" || c.DynamicPath
}

// newFlagSet defines the requestgen flags on a new FlagSet bound to cfg.
func newFlagSet(cfg *Config) (fs *flag.FlagSet, typeNames, buildTags, rateLimiter *string) {
	fs = flag.NewFlagSet("requestgen", flag.ContinueOnError)

	fs.BoolVar(&cfg.Debug, "debug", false, "debug mode")
	fs.BoolVar(&cfg.Version, "version", false, "print the requestgen version and exit")
	buildTags = fs.String("tags", "", "comma-separated list of build tags to apply")

	typeNames = fs.String("type", "", "comma-separated list of type names; must be set")
	fs.StringVar(&cfg.ApiMethod, "method", "GET", "api method: GET, POST, PUT, DELETE, default to GET")
	fs.StringVar(&cfg.ApiUrl, "url", "", "api url endpoint")
	fs.BoolVar(&cfg.DynamicPath, "dynamicPath", false, "enable dynamic API path")

	fs.StringVar(&cfg.ParameterType, "parameterType", "map", "the parameter type to build, valid: map or url, default: map")
	fs.StringVar(&cfg.ResponseTypeSel, "responseType", "interface{}", "the response type for decoding the API response, this type should be defined in the same package. if not given, interface{} will be used")
	fs.StringVar(&cfg.ResponseDataTypeSel, "responseDataType", "", "the data type in the response. this is used to decode data with the response wrapper")
	fs.StringVar(&cfg.ResponseDataField, "responseDataField", "", "the field name of the inner data of the response type")

	rateLimiter = fs.String("rateLimiter", "", "MUST be 'L+N/M', L is the burst, N is the events count, M is the time duration(s,ms). e.q. 3+2/1s")
	fs.StringVar(&cfg.SharedRateLimiterTypeName, "sharedRateLimiterTypeName", "", "the name of shared rate limiter")

	fs.BoolVar(&cfg.Stdout, "stdout", false, "output generated content to the stdout")
	fs.StringVar(&cfg.Output, "output", "", "output file name; default srcdir/<type>_requestgen.go")

	return fs, typeNames, buildTags, rateLimiter
}

// parseConfig parses the command line arguments (without the program name).
// Usage and flag errors are written to stderr. It returns flag.ErrHelp for
// -h/-help, and an error wrapping errUsage for unknown flags or a missing -type.
func parseConfig(args []string, stderr io.Writer) (*Config, error) {
	cfg := &Config{CommandLine: args}

	fs, typeNames, buildTags, rateLimiter := newFlagSet(cfg)
	fs.SetOutput(stderr)

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", errUsage, err)
	}

	if cfg.Version {
		return cfg, nil
	}

	if *typeNames == "" {
		fs.Usage()
		return nil, fmt.Errorf("%w: -type is required", errUsage)
	}

	cfg.TypeNames = strings.Split(*typeNames, ",")

	if *buildTags != "" {
		cfg.BuildTags = strings.Split(*buildTags, ",")
	}

	if *rateLimiter != "" {
		if cfg.SharedRateLimiterTypeName != "" {
			return nil, errors.New("please choose between -sharedRateLimiterTypeName and -rateLimiter")
		}

		var err error
		cfg.RateLimit, cfg.RateBurst, err = parseRateLimiter(*rateLimiter)
		if err != nil {
			return nil, err
		}
	}

	cfg.Patterns = fs.Args()
	if len(cfg.Patterns) == 0 {
		// Default: process whole package in current directory.
		cfg.Patterns = []string{"."}
	}

	return cfg, nil
}
