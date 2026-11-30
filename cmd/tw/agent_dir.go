package main

// tw agent setup [dir] / tw agent remove [dir] (issue #517): no argument is
// user scope (your home directory); a directory argument is project scope
// in that directory, as with tw init <dir> and tw dev [dir].

import (
	"os"
	"path/filepath"

	twagent "github.com/rosskukulinski/tailworks/agent"
)

// agentScopeFromArgs sets opts.Scope (and opts.Dir) from setup's
// positional arguments.
func agentScopeFromArgs(verb string, pos []string, home string, opts *twagent.Options) error {
	switch len(pos) {
	case 0:
		opts.Scope = twagent.ScopeUser
		return nil
	case 1:
	default:
		return fail("bad_request", "tw agent "+verb+" takes at most one project directory", "usage: tw "+usageOf("agent"))
	}
	d, err := filepath.Abs(pos[0])
	if err != nil {
		return fail("bad_request", err.Error())
	}
	if st, err := os.Stat(d); err != nil || !st.IsDir() {
		return fail("bad_request", pos[0]+" is not a directory").
			withFix("tw agent "+verb+" <dir>   (the project directory, for example .)",
				"to choose agents use --agent <id>   (claude, codex, cursor, gemini, opencode)")
	}
	// A project install in $HOME would write ~/AGENTS.md and ~/GEMINI.md,
	// which every agent reads in every project: that is what user scope is
	// for, and it writes elsewhere.
	if agentSameDir(d, home) {
		return fail("bad_request", pos[0]+" is your home directory, not a project").
			withFix("for your home directory run `tw agent " + verb + "` with no argument")
	}
	opts.Scope = twagent.ScopeProject
	opts.Dir = d
	return nil
}

// agentSameDir reports whether a and b name the same directory, through
// symlinks.
func agentSameDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}
