// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

// Package asserttestdata compares test output against committed expectation files.
//
// Set UPDATE_TESTDATA to a non-empty value to rewrite expectation files from
// the current output. Update mode always ends in t.Fatal so a leaked env var
// cannot produce a green run; re-run without UPDATE_TESTDATA to verify.
package asserttestdata

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const updateEnvVar = "UPDATE_TESTDATA"

// Assert compares got to the contents of path.
//
// When UPDATE_TESTDATA is set, the file is rewritten (if changed) and the test
// always fails with a message to re-run without the env var.
func Assert(t *testing.T, path, got string) {
	t.Helper()

	if os.Getenv(updateEnvVar) != "" {
		writeIfChanged(t, path, []byte(got))
		t.Fatalf("updated testdata %s; re-run without %s to verify", path, updateEnvVar)
	}

	//nolint:gosec // G703: path is a fixed fixture location supplied by test authors.
	want, err := os.ReadFile(path)
	require.NoError(
		t,
		err,
		"read testdata %s (set %s=1 to create it)",
		path,
		updateEnvVar,
	)
	assert.Equal(
		t,
		string(want),
		got,
		"testdata mismatch for %s (set %s=1 to update)",
		path,
		updateEnvVar,
	)
}

func writeIfChanged(t *testing.T, path string, data []byte) {
	t.Helper()

	//nolint:gosec // G703: path is a fixed fixture location supplied by test authors.
	old, err := os.ReadFile(path)
	if err == nil && bytes.Equal(old, data) {
		t.Logf("testdata unchanged: %s", path)
		return
	}

	//nolint:gosec // G703: path is a fixed fixture location supplied by test authors.
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	//nolint:gosec // G306: committed expectation files should be world-readable.
	require.NoError(t, os.WriteFile(path, data, 0o644))
	t.Logf("updated testdata: %s", path)
}
