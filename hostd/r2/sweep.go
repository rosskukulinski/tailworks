package r2

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RefsFunc answers which of ids (blobs of tenant's workload's bucket)
// the bucket's index names (mgmt's POST …/stores/r2/{name}/referenced).
// An error means "don't know": the sweep deletes none of them.
type RefsFunc func(ctx context.Context, tenant, workload, bucket string, ids []string) ([]string, error)

// sweepBatch is how many IDs one RefsFunc call asks about (the API takes
// 10000).
const sweepBatch = 1000

// SweepStats is what one sweep found.
type SweepStats struct {
	Buckets  int // bucket directories looked at
	Old      int // blobs older than the minimum age, asked about
	Swept    int // of those, unreferenced: handed to del
	Temp     int // abandoned partial writes (.put-*) removed
	Unsure   int // buckets skipped because mgmt didn't answer
	Recently int // blobs too young to ask about
}

// Sweep finds the blobs under f.Root that no bucket index names any more
// (#580) and hands their names to del (Deferred.Delete). Only blobs last
// written more than minAge before now are considered: a put writes its
// blob before the index row naming it, so a young blob may be about to be
// referenced. A bucket whose question fails is skipped whole. Abandoned
// partial writes older than minAge are removed directly (no index ever
// names them).
//
// Layout: <root>/t/<tenant>/w/<workload>/b/<bucket>/<id> (Name).
func (f *FS) Sweep(ctx context.Context, now time.Time, minAge time.Duration, refs RefsFunc, del func(name string), log *slog.Logger) SweepStats {
	var st SweepStats
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cutoff := now.Add(-minAge)
	for _, tenant := range subdirs(filepath.Join(f.Root, "t")) {
		for _, wl := range subdirs(filepath.Join(f.Root, "t", tenant, "w")) {
			for _, bucket := range subdirs(filepath.Join(f.Root, "t", tenant, "w", wl, "b")) {
				if ctx.Err() != nil {
					return st
				}
				if _, err := Name(tenant, wl, bucket, NewID()); err != nil {
					continue // not a directory hostd made
				}
				st.Buckets++
				f.sweepBucket(ctx, &st, cutoff, tenant, wl, bucket, refs, del, log)
			}
		}
	}
	return st
}

func (f *FS) sweepBucket(ctx context.Context, st *SweepStats, cutoff time.Time, tenant, wl, bucket string, refs RefsFunc, del func(string), log *slog.Logger) {
	dir := filepath.Join(f.Root, "t", tenant, "w", wl, "b", bucket)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var old []string
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		n := e.Name()
		switch {
		case strings.HasPrefix(n, ".put-"):
			if fi.ModTime().Before(cutoff) && os.Remove(filepath.Join(dir, n)) == nil {
				st.Temp++
			}
		case !ValidID(n):
		case fi.ModTime().Before(cutoff):
			old = append(old, n)
		default:
			st.Recently++
		}
	}
	st.Old += len(old)
	for i := 0; i < len(old); i += sweepBatch {
		ids := old[i:min(i+sweepBatch, len(old))]
		got, err := refs(ctx, tenant, wl, bucket, ids)
		if err != nil {
			st.Unsure++
			log.Info("r2 sweep: bucket skipped (mgmt did not say which blobs it references)", "tenant", tenant, "workload", wl, "bucket", bucket, "err", err)
			return
		}
		live := make(map[string]bool, len(got))
		for _, id := range got {
			live[id] = true
		}
		for _, id := range ids {
			if live[id] {
				continue
			}
			name, err := Name(tenant, wl, bucket, id)
			if err != nil {
				continue
			}
			st.Swept++
			del(name)
		}
	}
}

// subdirs lists dir's subdirectories (none if it can't be read).
func subdirs(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.Type()&fs.ModeType == fs.ModeDir {
			out = append(out, e.Name())
		}
	}
	return out
}
