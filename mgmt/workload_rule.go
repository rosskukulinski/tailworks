package mgmt

import "github.com/rosskukulinski/tailworks/hostd/bundle"

// workloadRule is bundle.ValidWorkload's rule in words, for error messages.
const workloadRule = "lowercase letters, digits and -, starting with a letter or digit, at most 41 characters"

// workloadNameErr is the deploy-time check of a workload name (#1129): mgmt
// refuses every name hostd/gen would refuse, so a deploy is never accepted
// here and then failed on the host. The spec's patterns check the same
// rule first; this is the second layer, for callers that skip the validator.
// It returns nil when name is valid.
func workloadNameErr(name string) *Error {
	if bundle.ValidWorkload(name) {
		return nil
	}
	return errf(400, "bad_request", "workload %q is not a valid workload name (%s)", name, workloadRule)
}
