package oci

import "regexp"

// registryRE is the distribution reference grammar's domain
// (distribution/reference: domain := host [':' port]): a host name of
// [A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])? labels (which covers an IPv4
// address) or a bracketed IPv6 literal, with an optional port. The
// registry becomes the origin of every registry URL (RegistryBase), so
// nothing else may pass (issue #999).
var registryRE = regexp.MustCompile(`^(?:\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*)(?::[0-9]{1,5})?$`)

// ValidRegistry reports whether s is a registry host[:port].
func ValidRegistry(s string) bool { return registryRE.MatchString(s) }
