package main

// digestCut is how much of an image digest a table column shows:
// "sha256:" and the first 12 hex digits, enough to tell images apart.
const digestCut = 19

// shortDigest is a digest for a table column: the first digestCut
// characters and "…" when it is longer than that, else the whole string.
// `tw image public ls` used to slice blindly and panicked on a digest
// shorter than the cut, as a malformed record or a future digest format
// gives (issue #984). The caller still wraps the result in tsafe, like the
// row's other fields.
func shortDigest(d string) string {
	rs := []rune(d)
	if len(rs) <= digestCut {
		return d
	}
	return string(rs[:digestCut]) + "…"
}
