package policy

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/rosskukulinski/tailworks/internal/tsapi"
)

// removeAPI is a policy API that answers 412 to the first conflicts writes.
type removeAPI struct {
	policy, etag          string
	conflicts             int
	reads, writes, landed int
}

func (f *removeAPI) GetPolicyHuJSON(context.Context) ([]byte, string, error) {
	f.reads++
	return []byte(f.policy), f.etag, nil
}
func (f *removeAPI) ValidatePolicy(context.Context, []byte) error { return nil }
func (f *removeAPI) SetPolicy(_ context.Context, b []byte, m string) (string, error) {
	f.writes++
	if f.conflicts > 0 || m != f.etag {
		f.conflicts--
		f.etag += "'"
		return "", &tsapi.APIError{Status: http.StatusPreconditionFailed}
	}
	f.landed++
	f.policy, f.etag = string(b), f.etag+"w"
	return f.etag, nil
}

// removePolicy: the operator's rules, then what tw policy --apply wrote
// for app "a" (tag:tw-a, its grant to tag:tw-db, the caller grant, its
// Service's approver, funnel) and for app "b".
const removePolicy = `// ours
{
  "groups": {"group:eng": ["alice@example.com"]},
  "tagOwners": {
    "tag:tw": ["autogroup:admin"],
    "tag:tw-mgmt": ["autogroup:admin", "tag:tw"],
    "tag:tw-host": ["autogroup:admin", "tag:tw"],
    "tag:db": ["autogroup:admin"], // the operator's
    "tag:tw-db": ["autogroup:admin", "group:eng"], // operator-defined, a tw tag
    "tag:tw-a": ["autogroup:admin", "tag:tw"],
    "tag:tw-b": ["autogroup:admin", "tag:tw"],
    "tag:tw-public": ["autogroup:admin", "tag:tw"],
  },
  "grants": [
    {"src": ["group:eng"], "dst": ["tag:db"], "ip": ["tcp:5432"]}, // keep me
    {"src": ["tag:tw-a"], "dst": ["tag:tw-db"], "ip": ["tcp:5432"]},
    {"src": ["autogroup:member"], "dst": ["tag:tw-a"], "ip": ["tcp:80"]},
    {"src": ["tag:tw-b"], "dst": ["tag:tw-db"], "ip": ["tcp:5432"]},
  ],
  "nodeAttrs": [
    {"target": ["tag:tw-public"], "attr": ["funnel"]},
  ],
  "autoApprovers": {
    "routes": {"10.0.0.0/8": ["group:eng"]},
    "services": {"svc:a": ["tag:tw-a"], "svc:b": ["tag:tw-b"]},
  },
}`

func removeA() Snippet {
	return Snippet{
		TagOwners: map[string][]string{"tag:tw-a": {"autogroup:admin", "tag:tw"}},
		Grants: []map[string]any{
			{"src": []string{"tag:tw-a"}, "dst": []string{"tag:tw-db"}, "ip": []string{"tcp:5432"}},
			{"src": []string{"autogroup:member"}, "dst": []string{"tag:tw-a"}, "ip": []string{"tcp:80"}},
		},
		AutoApprovers: AutoApprovers{Services: map[string][]string{"svc:a": {"tag:tw-a"}}},
	}
}

var callerOpts = Options{AllowSrcs: []string{"autogroup:member"}}

// TestRemoveWith: exactly a's entries go; b's, the operator's and the
// comments stay; VerifyRemovalOnly agrees.
func TestRemoveWith(t *testing.T) {
	out, rm, kept, err := RemoveWith([]byte(removePolicy), removeA(), callerOpts)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 0 || len(rm.Grants) != 2 || len(rm.TagOwners) != 1 || len(rm.AutoApprovers.Services) != 1 {
		t.Fatalf("removed %+v kept %v", rm, kept)
	}
	s := string(out)
	for _, gone := range []string{`"tag:tw-a"`, `"svc:a"`, `autogroup:member`} {
		if strings.Contains(s, gone) {
			t.Fatalf("%s still in:\n%s", gone, s)
		}
	}
	for _, stays := range []string{"// keep me", "// the operator's", `"tag:tw-b"`, `"svc:b"`, `"10.0.0.0/8"`, `"tag:tw-db"`, `"funnel"`, "group:eng"} {
		if !strings.Contains(s, stays) {
			t.Fatalf("%s gone from:\n%s", stays, s)
		}
	}
	if err := VerifyRemovalOnly([]byte(removePolicy), out, rm); err != nil {
		t.Fatal(err)
	}
	// Removing again: nothing is left to remove.
	again, rm2, _, err := RemoveWith(out, removeA(), callerOpts)
	if err != nil || !rm2.Empty() || string(again) != string(out) {
		t.Fatalf("second removal: %v %+v", err, rm2)
	}
}

// TestRemoveWithKeepsOperatorKeys: a key the operator defined or added an
// owner to stays, and a tag key something else still uses stays.
func TestRemoveWithKeepsOperatorKeys(t *testing.T) {
	r := Snippet{TagOwners: map[string][]string{
		"tag:tw-db": {"autogroup:admin", "tag:tw"}, // the operator owns it with group:eng
		"tag:tw-b":  {"autogroup:admin", "tag:tw"}, // b's grant and approver still use it
	}}
	out, rm, kept, err := RemoveWith([]byte(removePolicy), r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !rm.Empty() || string(out) != removePolicy || strings.Join(kept, ",") != "tag:tw-b" {
		t.Fatalf("removed %+v kept %v", rm, kept)
	}
	// An edited grant (another port) isn't tailworks' entry any more.
	edited := Snippet{Grants: []map[string]any{{"src": []string{"tag:tw-b"}, "dst": []string{"tag:tw-db"}, "ip": []string{"tcp:5433"}}}}
	if _, rm, _, err := RemoveWith([]byte(removePolicy), edited, Options{}); err != nil || !rm.Empty() {
		t.Fatalf("edited grant: %v %+v", err, rm)
	}
}

// TestRemoveWithChainedTags: a key referenced only by another key being
// removed goes with it.
func TestRemoveWithChainedTags(t *testing.T) {
	p := `{"tagOwners": {"tag:tw-x": ["autogroup:admin"], "tag:tw-x-obj": ["tag:tw-x"]}}`
	r := Snippet{TagOwners: map[string][]string{"tag:tw-x": {"autogroup:admin"}, "tag:tw-x-obj": {"tag:tw-x"}}}
	out, rm, kept, err := RemoveWith([]byte(p), r, Options{})
	if err != nil || len(rm.TagOwners) != 2 || len(kept) != 0 || strings.Contains(string(out), "tag:tw-x") {
		t.Fatalf("%v %+v %v\n%s", err, rm, kept, out)
	}
	// An ACL "tag:tw-x:80" destination keeps tag:tw-x (and so its owner).
	p = `{"tagOwners": {"tag:tw-x": ["autogroup:admin"]}, "acls": [{"action": "accept", "src": ["*"], "dst": ["tag:tw-x:80"]}]}`
	if _, rm, kept, err := RemoveWith([]byte(p), Snippet{TagOwners: map[string][]string{"tag:tw-x": {"autogroup:admin"}}}, Options{}); err != nil || !rm.Empty() || len(kept) != 1 {
		t.Fatalf("acl reference: %v %+v %v", err, rm, kept)
	}
}

// TestRemoveRefused: a removal naming anything tailworks wouldn't add, or
// its own infrastructure, is refused before the policy is read.
func TestRemoveRefused(t *testing.T) {
	for name, r := range map[string]Snippet{
		"operator tag":      {TagOwners: map[string][]string{"tag:db": {"autogroup:admin"}}},
		"operator grant":    {Grants: []map[string]any{{"src": []string{"group:eng"}, "dst": []string{"tag:db"}, "ip": []string{"tcp:5432"}}}},
		"infra tag":         {TagOwners: map[string][]string{"tag:tw-host": {"autogroup:admin", "tag:tw"}}},
		"tag:tw":            {TagOwners: map[string][]string{"tag:tw": {"autogroup:admin"}}},
		"infra grant":       {Grants: []map[string]any{{"src": []string{"tag:tw-host"}, "dst": []string{"tag:tw-mgmt"}, "ip": []string{"tcp:443"}}}},
		"caller w/o option": {Grants: []map[string]any{{"src": []string{"autogroup:member"}, "dst": []string{"tag:tw-a"}, "ip": []string{"tcp:80"}}}},
		"extra grant field": {Grants: []map[string]any{{"src": []string{"tag:tw-a"}, "dst": []string{"tag:tw-db"}, "srcPosture": []string{"x"}}}},
		"route approver":    {AutoApprovers: AutoApprovers{Services: map[string][]string{"10.0.0.0/8": {"tag:tw-a"}}}},
	} {
		api := &removeAPI{policy: removePolicy, etag: "e1"}
		if _, err := Remove(context.Background(), api, r, Options{}); err == nil || api.reads != 0 || api.writes != 0 {
			t.Errorf("%s: err %v, reads %d, writes %d", name, err, api.reads, api.writes)
		}
	}
}

// TestVerifyRemovalOnlyRefuses: anything but the named removals is caught.
func TestVerifyRemovalOnlyRefuses(t *testing.T) {
	good, rm, _, err := RemoveWith([]byte(removePolicy), removeA(), callerOpts)
	if err != nil {
		t.Fatal(err)
	}
	for name, after := range map[string]string{
		"operator grant gone": strings.Replace(string(good), `{"src": ["group:eng"], "dst": ["tag:db"], "ip": ["tcp:5432"]}, // keep me`, "", 1),
		"operator key gone":   regexp.MustCompile(`"tag:db":\s+\["autogroup:admin"\],`).ReplaceAllString(string(good), ""),
		"groups modified":     strings.Replace(string(good), "alice@", "mallory@", 1),
		"routes modified":     strings.Replace(string(good), `"10.0.0.0/8"`, `"0.0.0.0/0"`, 1),
		"grant added":         strings.Replace(string(good), `"grants": [`, `"grants": [{"src": ["*"], "dst": ["*"], "ip": ["*"]},`, 1),
		"nothing removed":     removePolicy,
	} {
		if after == string(good) {
			t.Fatalf("%s: the replacement didn't apply", name)
		}
		var re *RemovalError
		if err := VerifyRemovalOnly([]byte(removePolicy), []byte(after), rm); !errors.As(err, &re) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestRemoveRetry: If-Match, retried once on a conflict, then ErrConflict.
func TestRemoveRetry(t *testing.T) {
	api := &removeAPI{policy: removePolicy, etag: "e1", conflicts: 1}
	res, err := RemoveRetry(context.Background(), api, removeA(), callerOpts)
	if err != nil || !res.Changed || strings.Contains(api.policy, `"svc:a"`) {
		t.Fatalf("%v %+v", err, res)
	}
	api = &removeAPI{policy: removePolicy, etag: "e1", conflicts: 2}
	if _, err := RemoveRetry(context.Background(), api, removeA(), callerOpts); !errors.Is(err, ErrConflict) || api.policy != removePolicy {
		t.Fatalf("two conflicts: %v", err)
	}
}

// TestParseSnippet: the policy_apply audit record's "added" reads back.
func TestParseSnippet(t *testing.T) {
	a := removeA()
	a.NodeAttrs = PublicSnippet().NodeAttrs
	got, err := ParseSnippet(a.HuJSON())
	if err != nil || got.HuJSON() != a.HuJSON() {
		t.Fatalf("%v\n%s\nvs\n%s", err, got.HuJSON(), a.HuJSON())
	}
	if _, err := ParseSnippet(`"acls": []`); err == nil {
		t.Fatal("an unknown section parsed")
	}
}

// TestMergeThenRemove: removing exactly what a merge added gives back the
// policy as it was (semantically), except an owner appended to a key that
// existed before: that key stays, owners and all.
func TestMergeThenRemove(t *testing.T) {
	for _, before := range []string{removePolicy, `{}`, `{"grants": []}`} {
		added, err := Missing([]byte(before), removeA())
		if err != nil {
			t.Fatal(err)
		}
		merged, err := MergeWith([]byte(before), removeA(), callerOpts)
		if err != nil {
			t.Fatal(err)
		}
		if before == removePolicy {
			// Take a's entries out first, so the merge adds them back.
			before2, _, _, err := RemoveWith([]byte(removePolicy), removeA(), callerOpts)
			if err != nil {
				t.Fatal(err)
			}
			before = string(before2)
			added, _ = Missing(before2, removeA())
			if merged, err = MergeWith(before2, removeA(), callerOpts); err != nil {
				t.Fatal(err)
			}
		}
		out, rm, _, err := RemoveWith(merged, added, callerOpts)
		if err != nil {
			t.Fatal(err)
		}
		if rm.HuJSON() != added.HuJSON() {
			t.Errorf("removed\n%s\nnot what was added\n%s", rm.HuJSON(), added.HuJSON())
		}
		var a, b map[string]any
		parseStd([]byte(before), &b)
		parseStd(out, &a)
		if !equalJSON(dropEmpty(a), dropEmpty(b)) {
			t.Errorf("round trip from %.40q:\n%s", before, out)
		}
	}
}

// dropEmpty drops the empty sections a merge into a policy without them
// leaves behind after the removal.
func dropEmpty(m map[string]any) map[string]any {
	for k, v := range m {
		switch x := v.(type) {
		case []any:
			if len(x) == 0 {
				delete(m, k)
			}
		case map[string]any:
			dropEmpty(x)
			if len(x) == 0 {
				delete(m, k)
			}
		}
	}
	return m
}
