package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/rosskukulinski/tailworks/hostd/mgmtapi"
	"github.com/rosskukulinski/tailworks/internal/d1mig"
	"github.com/rosskukulinski/tailworks/internal/features"
)

// The D1 replay warning (ADR-038 as amended 2026-12-13, ADR-060 Q.15
// option b, issue #915). Without a DO bucket a D1 database lives in mgmt's
// journal (ADR-044, the bucketless mode), and a host that starts the
// workload without it rebuilds it by running the journaled statements
// again. SQL that SQLite evaluates at run time then gets new values: a
// `DEFAULT CURRENT_TIMESTAMP` column holds the time of the rebuild, a
// `random()` key a new number (docs/d1.md "How it works"). tw deploy says
// so, once per database, when the app's migrations use such SQL and the
// workload's host advertises no do-bucket feature (features.DOBucket).
// With a bucket the database lives in replicated DO storage and is
// restored as it was, not replayed (ADR-060 I.18), so nothing is said.

// d1ReplayUses lists, per D1 database of the app, the migrations that use
// non-deterministic SQL and what they use ("0002_stamps.sql:
// CURRENT_TIMESTAMP, random()"). A database whose migrations are
// deterministic, or has none, is absent.
func d1ReplayUses(a *app) (map[string][]string, error) {
	dbs, err := appD1Databases(a)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, db := range dbs {
		fs, err := d1mig.ScanNonDeterministic(filepath.Join(a.Dir, db.MigrationsDir))
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			out[db.DatabaseName] = append(out[db.DatabaseName], f.Migration+": "+strings.Join(f.Uses, ", "))
		}
	}
	return out, nil
}

// d1ReplayWarnings are tw deploy's warnings for the databases in uses
// (d1ReplayUses), one each, in name order, for a workload on host, which
// has no DO bucket.
func d1ReplayWarnings(host string, uses map[string][]string) []string {
	names := make([]string, 0, len(uses))
	for n := range uses {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		out = append(out, fmt.Sprintf("D1 database %s is journaled in mgmt (host %s has no DO bucket) and its migrations use non-deterministic SQL (%s): a rebuild after a move or a lost disk evaluates it again; bind such values from JS where they must not change (docs/d1.md)",
			n, host, strings.Join(uses[n], "; ")))
	}
	return out
}

// hostHasDOBucket reports whether host replicates Durable Object storage
// to a bucket: GET /v1/hosts/{id} lists the do-bucket feature.
func hostHasDOBucket(ctx context.Context, mc *mgmtapi.Client, host string) (bool, error) {
	var h struct {
		Features []string `json:"features"`
	}
	if err := mc.Do(ctx, "GET", "/v1/hosts/"+host, nil, &h); err != nil {
		return false, err
	}
	return features.DOBucket(h.Features) != "", nil
}

// noteD1Replay prints d1ReplayWarnings (unless --json) and adds them to
// the deploy result's warnings, after the workload is placed on host. It
// asks mgmt about the host only when a migration uses non-deterministic
// SQL, and says nothing when it can't tell (the migrations can't be read,
// the lookup fails): the deploy is done either way.
func noteD1Replay(ctx context.Context, mc *mgmtapi.Client, a *app, host string, asJSON bool, res *deployResult) {
	uses, err := d1ReplayUses(a)
	if err != nil || len(uses) == 0 {
		return
	}
	if bucket, err := hostHasDOBucket(ctx, mc, host); err != nil || bucket {
		return
	}
	ws := d1ReplayWarnings(host, uses)
	res.Warnings = append(slices.Clip(res.Warnings), ws...)
	if !asJSON {
		for _, w := range ws {
			fmt.Printf("! %s\n", w)
		}
	}
}
