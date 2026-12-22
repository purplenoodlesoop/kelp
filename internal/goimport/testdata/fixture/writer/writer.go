// Package writer changes a variable of another package.
package writer

import "example.com/fixture/purity"

func Change() { purity.Exported = 4 }
