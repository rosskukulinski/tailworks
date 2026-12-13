package bundle

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/rosskukulinski/tailworks/internal/cron"
)

// maxNodeCronPath bounds a node.crons path (with its query string).
const maxNodeCronPath = 512

// NodeCrons validates tailworks.jsonc node.crons, the Node runtime's
// Vercel-style path crons: on each schedule hostd sends GET <path> to the
// app. It returns the schedules (App.Crons, which the scheduler runs) and
// the path for each. The limits are the workerd runtime's (cron.MaxTriggers
// entries, each a valid expression), and a schedule may appear only once,
// because a run is identified by its schedule.
func NodeCrons(in []NodeCron) ([]string, map[string]string, error) {
	if len(in) == 0 {
		return nil, nil, nil
	}
	if len(in) > cron.MaxTriggers {
		return nil, nil, fmt.Errorf("bundle: node.crons: %d entries, at most %d are allowed", len(in), cron.MaxTriggers)
	}
	crons := make([]string, 0, len(in))
	paths := make(map[string]string, len(in))
	for i, c := range in {
		where := fmt.Sprintf("bundle: node.crons[%d]", i)
		if _, err := cron.Parse(c.Schedule); err != nil {
			return nil, nil, fmt.Errorf("%s: schedule: %w", where, err)
		}
		if err := validNodeCronPath(c.Path); err != nil {
			return nil, nil, fmt.Errorf("%s: path %q: %w", where, trunc(c.Path), err)
		}
		if p, dup := paths[c.Schedule]; dup {
			return nil, nil, fmt.Errorf("%s: schedule %q is already used for %q; each schedule may appear once (call both from one path, or offset one by a minute)", where, c.Schedule, p)
		}
		paths[c.Schedule] = c.Path
		crons = append(crons, c.Schedule)
	}
	return crons, paths, nil
}

func validNodeCronPath(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("missing")
	case len(p) > maxNodeCronPath:
		return fmt.Errorf("longer than %d bytes", maxNodeCronPath)
	case !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//"):
		return fmt.Errorf("must be an absolute path such as /api/cron")
	case strings.ContainsAny(p, "#\\"):
		return fmt.Errorf("must not contain '#' or '\\'")
	}
	for _, r := range p {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("must not contain spaces or control characters")
		}
	}
	if _, err := url.ParseRequestURI(p); err != nil {
		return fmt.Errorf("not a valid request path")
	}
	return nil
}

func trunc(s string) string {
	if len(s) > 64 {
		return s[:64] + "…"
	}
	return s
}
