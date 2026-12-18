// Copyright 2026 Nutanix. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckGeneratedFile_UpToDate(t *testing.T) {
	t.Parallel()

	versionMap := map[string]string{
		"v1.30": "v1.11.3",
		"v1.31": "v1.11.3",
	}

	dir := t.TempDir()
	outputPath := filepath.Join(dir, "coredns.go")

	if err := generateGoFile(versionMap, outputPath); err != nil {
		t.Fatalf("generateGoFile: %v", err)
	}

	if err := checkGeneratedFile(versionMap, outputPath); err != nil {
		t.Fatalf("expected up-to-date file to pass check, got: %v", err)
	}
}

func TestCheckGeneratedFile_OutOfDate(t *testing.T) {
	t.Parallel()

	versionMap := map[string]string{
		"v1.30": "v1.11.3",
		"v1.31": "v1.11.3",
	}

	dir := t.TempDir()
	outputPath := filepath.Join(dir, "coredns.go")

	if err := generateGoFile(versionMap, outputPath); err != nil {
		t.Fatalf("generateGoFile: %v", err)
	}

	staleMap := map[string]string{
		"v1.30": "v1.11.3",
		"v1.31": "v1.11.3",
		"v1.32": "v1.11.3",
	}

	err := checkGeneratedFile(staleMap, outputPath)
	if err == nil {
		t.Fatal("expected out-of-date file to fail check")
	}
	if !errors.Is(err, errMappingOutOfDate) {
		t.Fatalf("expected errMappingOutOfDate, got: %v", err)
	}
}

func TestCheckGeneratedFile_Missing(t *testing.T) {
	t.Parallel()

	versionMap := map[string]string{
		"v1.30": "v1.11.3",
	}

	err := checkGeneratedFile(versionMap, filepath.Join(t.TempDir(), "missing.go"))
	if err == nil {
		t.Fatal("expected missing file to fail check")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got: %v", err)
	}
}
