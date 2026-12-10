package main

import (
	"flag"
	"fmt"
	"log/slog"

	"github.com/rosskukulinski/tailworks/internal/flagsections"
)

// Deprecated tw-hostd flags. They stay registered for one release, because
// -self-upgrade hosts restart with their service unit's argv, but are left
// out of -help. Remove them in the release after.

// hostdIgnoredFlags were removed in #489: nothing set them, and each one's
// value is the default (or, for a test build, an environment variable:
// vmenv.go). Given, they are ignored with a warning naming the replacement.
var hostdIgnoredFlags = []struct{ name, instead string }{
	{"container-image-cache", "the cache is <data-dir>/images"},
	{"firecracker", "set TW_VM_FIRECRACKER to use another firecracker binary"},
	{"install-prefix", "-self-upgrade upgrades the install.sh prefix this tw-hostd runs from"},
	{"jailer", "set TW_VM_JAILER to use another jailer binary"},
	{"vm-container-kernel", "set TW_VM_CONTAINER_KERNEL to use another erofs-capable guest kernel for containers"},
	{"vm-helper", "set TW_VM_HELPER to use another tw-vmhelper socket"},
	{"vm-kernel", "set TW_VM_KERNEL to use another guest kernel"},
	{"vm-rootfs", "set TW_VM_ROOTFS to use another guest image"},
	{"vz-vmm", "set TW_VZ_VMM to use another tw-vz VMM"},
}

// hostdDeprecated holds the deprecated flags' values.
type hostdDeprecated struct {
	defaultTier *string
}

// hostdDeprecatedFlags registers the deprecated flags on fs, hidden from
// its usage.
func hostdDeprecatedFlags(fs *flag.FlagSet, sec *flagsections.Sections) *hostdDeprecated {
	d := &hostdDeprecated{
		defaultTier: fs.String("default-tier", "", "deprecated and ignored: set the tier per tenant (tw tenant set <tenant> --tier microvm) or per deployment (\"tier\" in tailworks.jsonc)"),
	}
	sec.Hide("default-tier")
	for _, f := range hostdIgnoredFlags {
		fs.String(f.name, "", "deprecated and ignored: "+f.instead)
		sec.Hide(f.name)
	}
	return d
}

// check refuses or warns about the deprecated flags given on fs.
func (d *hostdDeprecated) check(fs *flag.FlagSet, log *slog.Logger) error {
	if err := hostdCheckDefaultTier(*d.defaultTier, log); err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for _, f := range hostdIgnoredFlags {
		if given[f.name] {
			log.Warn(fmt.Sprintf("-%s is deprecated and ignored (%s); remove it from this host's command line", f.name, f.instead))
		}
	}
	return nil
}

// hostdCheckDefaultTier handles the removed -default-tier. "process" was
// already the default, so it is ignored with a warning. "microvm" is refused:
// ignoring it would quietly run unlabelled deployments in the process tier,
// and it was never a per-host floor anyway (a deployment's or tenant's tier
// overrode it, and mgmt placement never saw it).
func hostdCheckDefaultTier(tier string, log *slog.Logger) error {
	switch tier {
	case "":
		return nil
	case "process":
		log.Warn("-default-tier is deprecated and ignored (process is the default); remove it from this host's command line")
		return nil
	default:
		return fmt.Errorf("-default-tier %s: the flag was removed; set the tier per tenant (tw tenant set <tenant> --tier microvm) or per deployment (\"tier\": \"microvm\" in tailworks.jsonc), then drop -default-tier from this host's command line. The host default was never an isolation floor: a deployment's or tenant's tier overrode it, and mgmt placement could not see it", tier)
	}
}
