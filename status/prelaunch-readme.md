# prelaunch-readme

Issues #862 (README first screen and dead ends) and #870 (user-facing docs
pointing into STATUS.md, branch names and `status/`), plus the README
Discussions line from #859.

## Done

- README: status/platforms/licence line after the first paragraph; the
  compat caveats replaced by a short pitch linking the compatibility table
  and Concepts; the demo GIF links `#quick-start`; expected output after the
  `npx tailworks dev` line; `get.sh` comment and a link to "Verify a
  release"; links for `tw host add`, `tw link`, build from source
  (CONTRIBUTING.md#set-up); first uses of `tw-mgmt`, WhoIs, facet mode and
  tenant link Concepts; Cursor "(per project)"; four table notes aligned
  with COMPAT.md; "Questions: GitHub Discussions." in Docs.
- `docs/demo.md` opens by saying it is the recording script.
- #870: every row of the issue's table. New issues #972 (Node runtime in
  the microVM tier) and #973 (cron triggers for the Node runtime) give
  `docs/node-tier.md` and `docs/cron-triggers.md` something to link.

## Not done

- No FAQ link: `docs/faq.md` doesn't exist yet (#857).
- `docs/design/adr/031-pre-joined-node-pool.md` still cites STATUS.md, and
  `docs/design/upstream/*.patch` carry the author's email in their git
  headers; both are design records, outside #870's table.
