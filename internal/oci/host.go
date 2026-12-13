package oci

import "regexp"

// hostRE is the distribution reference grammar's domain (issue #999):
//
//	domain := host [':' port]
//	host   := DNS name of [A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])? labels
//	          (an IPv4 address is one) | '[' IPv6 hex and colons ']'
//
// The port is at most five digits. The registry becomes the origin of
// every registry URL, so anything else ("ghcr.io#evil", "a b.c", ".com")
// is refused rather than dialled.
var hostRE = regexp.MustCompile(`^(?:\[[0-9A-Fa-f:]+\]|[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*)(?::[0-9]{1,5})?$`)

// ValidRegistry reports whether s is a registry host[:port] of the
// distribution reference grammar.
func ValidRegistry(s string) bool { return hostRE.MatchString(s) }
