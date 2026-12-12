Last update: 2026-12-12 PT. mgmt UI hides stopped deployments and dead objects by default (#839).

# ui-hide-stopped

Issue #839: the admin UI matches `tw ls`.

- `mgmt/ui/hidden.go`: `?all=1` toggle (`hideToggle`), client-side filters
  for the overview and tenant pages (they already read every object, and the
  tenant page's live count and per-status counts still count all of them),
  and `ui.LiveStatuses`, a copy of `mgmt.LiveStatuses` checked by
  `TestUILiveStatuses` (mgmt).
- `/ui/objects` asks `/v1/objects` for the live statuses unless `?status=`
  or `?all=1` is set, so the 5000-object scan cap applies to live objects.
  It can't count what it didn't fetch, so it says which statuses are hidden
  rather than how many.
- The toggle sits inside each section's `data-live` region; app.js
  refreshes from `location.href`, so `all=1` survives a refresh. The pager
  and the filter form keep `all=1`.

Tests: see the PR.
