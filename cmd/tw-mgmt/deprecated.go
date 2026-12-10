package main

import (
	"flag"
	"log/slog"

	"github.com/rosskukulinski/tailworks/internal/flagsections"
)

// Deprecated tw-mgmt flags (#489). They stay registered for one release, so
// an older `tw up` or a saved service command line keeps starting, but are
// left out of -help and ignored. Remove them in the release after.

// mgmtDeprecatedFlags registers the deprecated flags on fs, hidden from its
// usage. It returns -version's value.
func mgmtDeprecatedFlags(fs *flag.FlagSet, sec *flagsections.Sections) *string {
	v := fs.String("version", "", "deprecated and ignored: the version is built in")
	sec.Hide("version")
	return v
}

// mgmtWarnDeprecated logs each deprecated flag that was given.
func mgmtWarnDeprecated(version string, log *slog.Logger) {
	if version != "" {
		log.Warn("-version is deprecated and ignored (the version is built in); remove it from this command line")
	}
}
