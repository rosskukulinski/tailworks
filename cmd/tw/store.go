package main

// `tw store`: operations on a workload's platform stores (KV namespaces,
// D1 databases, R2 bucket indexes) that are the same for every kind, for
// stores handed over to replicated DO storage (ADR-060):
//
//	tw store recover <d1|kv> <name> --from-journal   rebuild it from the journal mgmt retired at the hand-over
//	tw store rejournal <d1|kv|r2> <name> [--release] rebuild mgmt's journal from it and keep it journaled (before turning the DO bucket off)
//
// The name is the store's name or its binding in the app's wrangler
// config, as `tw d1` and `tw kv` resolve it.

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/rosskukulinski/tailworks/mgmt"
)

const storeUsageLine = "store recover <d1|kv> <NAME> --from-journal [--yes] | store rejournal <d1|kv|r2> <NAME> [--release]   [--workload <workload>] [--tenant <tailnet>]"

func storeUsage() string { return "usage: tw " + usageOf("store") }

// storeCmdVerbs are tw store's commands and how many arguments each takes.
var storeCmdVerbs = map[string]int{
	"recover":   2,
	"rejournal": 2,
}

type storeCmdResult struct {
	Workload string          `json:"workload"`
	TenantID string          `json:"tenantID"`
	Kind     string          `json:"kind"`
	Name     string          `json:"name"`
	Store    *mgmt.StoreInfo `json:"store,omitempty"`
}

type storeCmdOpts struct {
	tenant, workload *string
	fromJournal, yes *bool

	// rejournal
	release *bool
}

func storeCmdFlags(f *flags, verb string) *storeCmdOpts {
	o := &storeCmdOpts{fromJournal: new(bool), yes: new(bool), release: new(bool)}
	o.tenant = tenantFlag(f)
	o.workload = f.String("workload", "", "workload whose store it is (default: the app in the current directory)")
	if onVerb(verb, "recover") {
		o.fromJournal = f.Bool("from-journal", false, "rebuild the store from the journal mgmt retired when it handed over (required: the only source there is)")
		o.yes = yesFlag(f)
	}
	if onVerb(verb, "rejournal") {
		o.release = f.Bool("release", false, "remove the pin a rebuild left instead: the store hands over to replicated DO storage again where its workload's storage is replicated")
	}
	return o
}

func cmdStore(args []string) error {
	verb, args, complete := scanVerb(args, func(f *flags) { storeCmdFlags(f, anyVerb) }, func(string) int { return 1 })
	n, ok := storeCmdVerbs[verb]
	if complete && !ok {
		return fail("bad_request", fmt.Sprintf("unknown command %q", verb), storeUsage())
	}
	if !complete && verb != "" {
		return needsSubcommand("store")
	}
	f := newFlags("store")
	o := storeCmdFlags(f, verb)
	rest, err := f.parse(args)
	if err != nil {
		return err
	}
	if !complete {
		return needsSubcommand("store")
	}
	if len(rest) != n {
		return fail("bad_request", fmt.Sprintf("tw store %s takes the store's kind and name", verb), storeUsage())
	}
	kind := rest[0]
	if kind != "d1" && kind != "kv" && (verb != "rejournal" || kind != "r2") {
		kinds := "d1 and kv"
		if verb == "rejournal" {
			kinds = "d1, kv and r2"
		}
		return fail("bad_request", fmt.Sprintf("tw store %s works on %s stores, not %q", verb, kinds, kind), storeUsage())
	}
	if verb == "recover" && !*o.fromJournal {
		return fail("bad_request", "tw store recover needs --from-journal: it rebuilds the store from the journal mgmt retired when the store handed over to replicated DO storage").
			withFix("tw store recover " + kind + " " + rest[1] + " --from-journal")
	}

	workload := *o.workload
	a, appErr := loadApp(".", "")
	if appErr != nil {
		a = nil
	}
	if workload == "" {
		if a == nil {
			return appWorkloadErr(".", "store "+verb, appErr, "") // appworkload.go
		}
		workload = a.Name
	}
	if workloadLabel(workload) != workload {
		return fail("bad_request", fmt.Sprintf("workload %q is not a DNS label", workload))
	}
	name := rest[1]
	if a != nil && a.Name == workload {
		bs, err := appStores(a, kind)
		if err != nil {
			return err
		}
		name = storeName(bs, name)
	}
	if !mgmt.ValidStoreName(name) {
		return fail("bad_request", fmt.Sprintf("bad store name %q", name))
	}
	if verb == "recover" {
		if err := confirmDestroy(f, *o.yes, fmt.Sprintf("recovering %s store %s replaces its data with what it held when it handed over to replicated DO storage: every write since is lost", kind, name),
			name, fmt.Sprintf("tw store recover %s %s --from-journal", kind, name)); err != nil {
			return err
		}
	}

	s, err := openState(*f.stateDir)
	if err != nil {
		return err
	}
	if err := s.requireUp(); err != nil {
		return err
	}
	tn, err := s.tenant(*o.tenant)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	path := "/v1/tenants/" + url.PathEscape(tn.TenantID) + "/workloads/" + url.PathEscape(workload) + "/stores/" + kind + "/" + url.PathEscape(name)
	hdr := map[string]string{"Tw-Actor": actor()}
	res := storeCmdResult{Workload: workload, TenantID: tn.TenantID, Kind: kind, Name: name}
	var st mgmt.StoreInfo
	if verb == "rejournal" {
		if err := s.mgmt().DoHeaders(ctx, "POST", path+"/rejournal", map[string]any{"release": *o.release}, &st, hdr); err != nil {
			return err
		}
		res.Store = &st
		emit(f, res, func() {
			if *o.release {
				fmt.Printf("✓ released %s store %s of workload %s: it hands over to replicated DO storage again where its workload's storage is replicated\n", kind, name, workload)
				return
			}
			fmt.Printf("✓ rebuilt mgmt's journal of %s store %s (workload %s) from its live copy: %d entries; it stays journaled (tw store rejournal %s %s --release to undo)\n", kind, name, workload, st.Entries, kind, name)
		})
		return nil
	}
	if err := s.mgmt().DoHeaders(ctx, "POST", path+"/recover", map[string]any{}, &st, hdr); err != nil {
		return err
	}
	res.Store = &st
	emit(f, res, func() {
		at := ""
		if st.Retired != nil {
			at = " (" + time.UnixMilli(st.Retired.At).UTC().Format(time.RFC3339) + ")"
		}
		fmt.Printf("✓ recovered %s store %s of workload %s from its retired journal: it holds what it held at the hand-over%s\n", kind, name, workload, at)
	})
	return nil
}
