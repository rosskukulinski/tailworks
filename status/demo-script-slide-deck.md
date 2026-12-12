# demo-script-slide-deck: demo talk (script + slides)

A 10-minute talk track for presenting tailworks live, in `demo-talk/`:

- `SCRIPT.md`: what to say and type, act by act, with day-before setup,
  fallbacks, cleanup and likely questions. Four live acts: deploy and
  identity (`hello`), static site (`static-site`), compat (Cloudflare's
  to-do-list-kv template, unmodified), and the `triage-desk` helpdesk on an
  LLM gateway on the tailnet, ending with a grant edit that cuts the app off
  from the gateway. `scripts/demo.sh` is the optional bonus and the backup.
- `slides.html`: a 12-slide self-contained deck (arrow keys, N for notes,
  F for full screen), with diagrams of hosts and nodes, a request's path in
  and out, and the isolation tiers, plus background slides on Workers,
  Durable Objects and workerd. Then 5 command slides for the stage (click
  to copy, R jumps there).
- `png/`: slides 1–12 rendered at 1440×810.

No code changes. Nothing here has been rehearsed against a live install yet.

## Checks

- `make lint`: passed (after merging origin/master at 1a019576).
- `make test`: not run (no code changed).
- Not docs-only (`.html` and `.png` files), so the full gates apply; no
  extra suites apply, since no code changed.
- Slide 6 reworded: the SSRF guard always applies; what can be turned off
  is internet egress (`tailnet.egress.internet`). `png/slide-06.png`
  re-rendered with headless Chrome at 1440×810; `make lint` not rerun
  (HTML and PNG only).
- Slide 9 retitled "Current compatibility with Cloudflare";
  `png/slide-09.png` re-rendered the same way.
- `SCRIPT.md` brought in line with the slides: slides 1, 6, 8, 9 and 10 in
  the slide-by-slide list, and Act 3 now says Workers AI, Vectorize and
  Browser Rendering are "not supported yet", as slide 9's table does.
- Slides 13–17: the on-stage commands from `SCRIPT.md`, one slide per act
  plus bonus and cleanup; click to copy, a saved tailnet name fills
  `<tailnet>` (an unfilled one won't copy), R jumps there. Tested in
  Playwright Chromium at 1440×810: arrows/Home/End/R, typing in the tailnet
  box doesn't navigate, copy succeeds, nothing overflows. No PNGs for these
  (they're interactive).
