package main

import (
	"bytes"
	"go/format"
	"os"
)

// isDirectory reports whether the named file is a directory.
func isDirectory(name string) (bool, error) {
	info, err := os.Stat(name) //nolint:gosec // path comes from the CLI user
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

func formatBuffer(buf bytes.Buffer) []byte {
	debugf("formatting source code with %d bytes...", buf.Len())

	p := newProfile("formatSource")
	defer p.stop()

	src, err := format.Source(buf.Bytes())
	if err != nil {
		// Should never happen, but can arise when developing this code.
		// The user can compile the output to see the error.
		errorf("internal error: invalid Go generated: %s; compile the package to analyze the error", err)
		return buf.Bytes()
	}

	return src
}
