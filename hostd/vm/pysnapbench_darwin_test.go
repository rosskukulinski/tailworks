//go:build pysnapbench && darwin

package vm

import "testing"

func pySnapBackend(t *testing.T) *Backend { return vzBackend(t, false) }
