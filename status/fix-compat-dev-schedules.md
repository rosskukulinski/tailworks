Last update: 2026-12-12 11:50 PT. ag-next-schedules probe flake fixed (#830).

## ag-next-schedules flake (#830)

Nightly run 48952529549 failed `TestCompatDev/projects/ag-next-schedules`
with "the cancelled cron schedule is still pending". This was a probe bug,
not a runtime regression. The probe searched the raw GET body for
substrings:

- The check for the cancelled cron searched the whole body for the cron's
  ID. When the `* * * * *` cron fired on a minute boundary during the
  probe, its ID showed up in `delivered[].scheduleId`, though `pending` no
  longer had it.
- The wait for the one-shot reminder (`"message":"compat reminder"` plus
  `"deliveredBy":"compat-`) could match the still-pending reminder's
  payload and the cron's delivery, so it didn't actually wait for the
  reminder.

The probe now parses the state and matches IDs: it waits until
`delivered` has the reminder's schedule ID, then checks that `pending`
doesn't hold the cron's ID.

Tests:

- Reproduced the old failure by starting the single-project run at :50
  (old binary: PASS at :48 and :52, FAIL at :50 with the cron's ID in
  `delivered`). New binary: PASS at :48, :49, :50 (x3), :51 and :52.
- `TW_COMPAT_ONLY='^ag-next-schedules$' make e2e-compat-dev`: PASS.
