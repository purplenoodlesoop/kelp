//go:build tools

// Package tools records the Go packages that only the generated code
// imports. Generated code lives under _line/, a directory "go mod tidy" and
// "go mod vendor" skip, so without this file they would drop the
// requirement or leave it out of vendor/.
package tools

import _ "github.com/google/uuid"
