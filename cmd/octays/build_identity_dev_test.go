//go:build dev

package main

import (
	"testing"

	"octays/internal/buildinfo"
)

func TestDevBuildUsesDevelopmentIdentity(t *testing.T) {
	if buildinfo.ProductName != "Octays Dev" || mainWindowTitle() != "Octays Dev" {
		t.Fatalf("ProductName = %q, window title = %q", buildinfo.ProductName, mainWindowTitle())
	}
}
