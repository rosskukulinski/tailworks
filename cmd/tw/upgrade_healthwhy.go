package main

// upgradeHealthWhy is why the upgrade health gate hasn't passed yet. It is
// the last check's reason, except that a check mgmt didn't answer doesn't
// hide what mgmt said earlier in the window (#827): a release that runs
// the wrong version and then stalls a moment is reported by its version,
// not only as "context deadline exceeded".
type upgradeHealthWhy struct {
	last     string // the last check's reason
	answered string // the last reason mgmt itself gave (a version, not ok, a deployment)
}

// noAnswer records a check mgmt didn't answer.
func (w *upgradeHealthWhy) noAnswer(why string) { w.last = why }

// answer records a check mgmt answered that didn't pass.
func (w *upgradeHealthWhy) answer(why string) { w.last, w.answered = why, why }

func (w upgradeHealthWhy) String() string {
	switch {
	case w.last == "":
		return "not answering"
	case w.answered == "" || w.answered == w.last:
		return w.last
	}
	return w.answered + "; then " + w.last
}
