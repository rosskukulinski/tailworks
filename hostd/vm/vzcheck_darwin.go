//go:build darwin

package vm

// Check is Available plus tw-vz's Rosetta for Linux state ("installed",
// "notinstalled", …), for tw doctor's microvm_tier row.
func Check(cfg Config) (rosetta string, err error) { return check(cfg) }
