package driver

import "kelp/internal/diag"

// Diagnostic codes of the driver: E0001-E0099, and E0600-E0699 for
// interface files. Add codes at the end of a range; never renumber.
const (
	CodeFileNotFound   diag.Code = "E0001" // a path on the command line does not exist
	CodeModuleNotFound diag.Code = "E0002" // an import names a module in no source root
	CodeImportCycle    diag.Code = "E0003" // modules import each other (the message lists the cycle)
	CodeBadModuleName  diag.Code = "E0004" // a file whose path is not a valid module name
	CodeNoProject      diag.Code = "E0005" // no go.mod above the working directory
	CodeGoBuild        diag.Code = "E0006" // "go build" failed on emitted code
	CodeNoMain         diag.Code = "E0007" // the main module does not export main
	CodeTestCrashed    diag.Code = "E0008" // the test binary exited without reporting every test
	CodeInternal       diag.Code = "E0009" // a compiler phase panicked or broke its contract (a compiler bug)
	CodeOutsideProject diag.Code = "E0010" // a path on the command line is outside the project root
	CodeGoCommand      diag.Code = "E0011" // the go command failed for a reason outside the generated code, or is missing
	CodeWrapperDeps    diag.Code = "E0012" // go.mod lacks a Go module a wrapper library needs, or has an older version
	CodeGoTypeExposed  diag.Code = "E0013" // a wrapper library's visible API mentions a Go type
	CodeReduced        diag.Code = "E0015" // the reduced source given to compile-module is not the module's
	CodePackage        diag.Code = "E0016" // a Kelp package cannot be used: unreadable, or a module name taken twice
	CodeLibraryOut     diag.Code = "E0017" // a library that cannot be written where it should go, or has nothing for C
	CodeNeedsSystem    diag.Code = "E0018" // a program for another platform has a Go package that needs C

	CodeBadInterface diag.Code = "E0600" // an interface file that does not decode
)
