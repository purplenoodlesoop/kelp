package driver

import "line/internal/diag"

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

	CodeBadInterface diag.Code = "E0600" // an interface file that does not decode
)
