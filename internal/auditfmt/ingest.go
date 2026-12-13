package auditfmt

import (
	"fmt"
	"strings"
)

// IngestNote renders mgmt's note on a host record (the `ingest` field of
// GET /v1/audit; issue #879) for `tw audit`'s text view and the console:
// the host had lost the object's workload when the record arrived, or the
// record's ts was placed at the edge of mgmt's window. "" when there is
// nothing to say. The fields are AuditIngest's (mgmt/audit_ingest_checks.go).
func IngestNote(servedByStale bool, assignedTo, tsOriginal, tsClamp string) string {
	var parts []string
	if servedByStale {
		switch assignedTo {
		case "":
			parts = append(parts, "host no longer assigned this workload (undeployed)")
		default:
			parts = append(parts, fmt.Sprintf("host no longer assigned this workload (%s is)", assignedTo))
		}
	}
	switch tsClamp {
	case "":
	case "invalid":
		parts = append(parts, fmt.Sprintf("time set by mgmt: the host's was not a time (%q)", tsOriginal))
	default:
		parts = append(parts, fmt.Sprintf("time clamped by mgmt (the host said %s, %s)", tsOriginal, tsClamp))
	}
	if len(parts) == 0 {
		return ""
	}
	return "⚠ " + strings.Join(parts, "; ")
}
