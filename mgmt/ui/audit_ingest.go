package ui

import "github.com/rosskukulinski/tailworks/internal/auditfmt"

// auditIngest is mgmt's note on a host record (GET /v1/audit `ingest`,
// mgmt.AuditIngest; issue #879).
type auditIngest struct {
	ServedByStale bool   `json:"servedByStale"`
	AssignedTo    string `json:"assignedTo"`
	TSOriginal    string `json:"tsOriginal"`
	TSClamp       string `json:"tsClamp"`
}

// describe renders an audit record's detail the way `tw audit` does
// (cmd/tw/ops.go describe), with mgmt's ingest note after it when the
// record has one. names maps object IDs to node names.
func describe(r auditRecord, names map[string]string) string {
	text := describeText(r, names)
	if n := r.Ingest; n != nil {
		if note := auditfmt.IngestNote(n.ServedByStale, n.AssignedTo, n.TSOriginal, n.TSClamp); note != "" {
			text += " " + note
		}
	}
	return text
}
