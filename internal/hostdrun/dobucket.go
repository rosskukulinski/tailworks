package hostdrun

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/rosskukulinski/tailworks/hostd/dobucket"
)

// checkDOBucket checks the DO bucket before the host starts any workload
// (hostd/dobucket/check.go). It runs in tw-hostd -do-bucket and in the host
// inside a single-process tw up --do-bucket alike. A bucket that can't do
// what workerd's cluster mode needs (conditional writes, one winner when
// writers race), or that refuses the credentials, stops the host:
// replicating to it would not be safe, and quietly keeping DO storage local
// would split it from the bucket. A bucket that doesn't answer only warns:
// replicated workloads wait for it (bucket_unreachable), as they would
// after any outage.
func checkDOBucket(ctx context.Context, b *dobucket.Config, log *slog.Logger) error {
	if b == nil {
		return nil
	}
	err := b.Check(ctx)
	switch {
	case err == nil:
		log.Info("do-bucket: check passed", "bucket", b.String())
		return nil
	case dobucket.IsCheckKind(err, dobucket.CheckUnreachable):
		log.Warn("do-bucket: check could not reach the bucket; starting anyway, replicated workloads wait for it", "bucket", b.String(), "err", err)
		return nil
	}
	return fmt.Errorf("do-bucket %s: %w (docs/do-replication.md#which-buckets-work, docs/errors.md#do_bucket_unsupported)", b.String(), err)
}
