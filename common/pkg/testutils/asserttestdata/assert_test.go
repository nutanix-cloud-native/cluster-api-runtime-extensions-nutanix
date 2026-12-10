// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package asserttestdata

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssert_Matches(t *testing.T) {
	t.Setenv(updateEnvVar, "")

	dir := t.TempDir()
	path := filepath.Join(dir, "expected.yaml")
	require.NoError(t, os.WriteFile(path, []byte("foo: bar\n"), 0o644))

	Assert(t, path, "foo: bar\n")
}

func TestAssert_Mismatch(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "expected.yaml")
	require.NoError(t, os.WriteFile(path, []byte("foo: bar\n"), 0o644))

	// Drive Assert in a subprocess so t.FailNow from require/assert does not
	// abort this parent test process incorrectly when we only want to observe failure.
	cmd := exec.Command(os.Args[0], "-test.run=TestAssert_MismatchHelper", "-test.v")
	cmd.Env = append(
		os.Environ(),
		"ASSERT_TESTDATA_HELPER=mismatch",
		"ASSERT_TESTDATA_PATH="+path,
		updateEnvVar+"=",
	)
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "mismatch should fail the helper test; output:\n%s", out)
	assert.Contains(t, string(out), "testdata mismatch")
}

func TestAssert_MismatchHelper(t *testing.T) {
	if os.Getenv("ASSERT_TESTDATA_HELPER") != "mismatch" {
		t.Skip("helper process")
	}
	Assert(t, os.Getenv("ASSERT_TESTDATA_PATH"), "foo: changed\n")
}

func TestAssert_MissingFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "missing.yaml")
	cmd := exec.Command(os.Args[0], "-test.run=TestAssert_MissingFileHelper", "-test.v")
	cmd.Env = append(
		os.Environ(),
		"ASSERT_TESTDATA_HELPER=missing",
		"ASSERT_TESTDATA_PATH="+path,
		updateEnvVar+"=",
	)
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "missing file should fail; output:\n%s", out)
	assert.Contains(t, string(out), updateEnvVar)
}

func TestAssert_MissingFileHelper(t *testing.T) {
	if os.Getenv("ASSERT_TESTDATA_HELPER") != "missing" {
		t.Skip("helper process")
	}
	Assert(t, os.Getenv("ASSERT_TESTDATA_PATH"), "foo: bar\n")
}

func TestAssert_UpdateModeWritesAndFatals(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "subdir", "expected.yaml")

	cmd := exec.Command(os.Args[0], "-test.run=TestAssert_UpdateModeHelper", "-test.v")
	cmd.Env = append(
		os.Environ(),
		"ASSERT_TESTDATA_HELPER=update",
		"ASSERT_TESTDATA_PATH="+path,
		updateEnvVar+"=1",
	)
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "update mode must end in failure; output:\n%s", out)
	assert.Contains(t, string(out), "re-run without "+updateEnvVar)

	got, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	assert.Equal(t, "new: value\n", string(got))
}

func TestAssert_UpdateModeHelper(t *testing.T) {
	if os.Getenv("ASSERT_TESTDATA_HELPER") != "update" {
		t.Skip("helper process")
	}
	Assert(t, os.Getenv("ASSERT_TESTDATA_PATH"), "new: value\n")
}

func TestAssert_UpdateModeUnchangedStillFatals(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "expected.yaml")
	require.NoError(t, os.WriteFile(path, []byte("same\n"), 0o644))

	cmd := exec.Command(os.Args[0], "-test.run=TestAssert_UpdateModeUnchangedHelper", "-test.v")
	cmd.Env = append(
		os.Environ(),
		"ASSERT_TESTDATA_HELPER=update-unchanged",
		"ASSERT_TESTDATA_PATH="+path,
		updateEnvVar+"=1",
	)
	out, err := cmd.CombinedOutput()
	require.Error(t, err, "update mode must fail even when content is unchanged; output:\n%s", out)
	assert.Contains(t, string(out), "re-run without "+updateEnvVar)
	assert.Contains(t, string(out), "testdata unchanged")
}

func TestAssert_UpdateModeUnchangedHelper(t *testing.T) {
	if os.Getenv("ASSERT_TESTDATA_HELPER") != "update-unchanged" {
		t.Skip("helper process")
	}
	Assert(t, os.Getenv("ASSERT_TESTDATA_PATH"), "same\n")
}
