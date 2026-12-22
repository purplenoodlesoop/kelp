package emit

import "kelp/internal/diag"

// Diagnostic codes of the emitter: E0700-E0799. The emitter returns plain
// errors; the driver reports them with these codes.
const (
	// CodeInternal: the emitter failed on core from a successful check (a
	// compiler bug).
	CodeInternal diag.Code = "E0700"
	// CodeCopied is goimport.CodeWritesCopy, which the checker reports too.
	CodeCopied diag.Code = "E0516"
)
