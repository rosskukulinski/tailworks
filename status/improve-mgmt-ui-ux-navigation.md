Last update: 2026-12-12 21:15 PT. Admin UI navigation and affordance pass.

# Admin UI: sidebar nav, list pages, link/button affordances

## What changed

- **Navigation** (`mgmt/ui/nav.go`, layout.html `sidenav`): a grouped left
  sidebar replaces the four-link top bar. Overview; Workloads (Deployments,
  Objects); Infrastructure (Hosts, admins only; Tenants); Governance
  (Approvals, Audit log). `navSection` maps any UI path to its item, so a
  detail or logs page keeps its area marked (`aria-current="page"`). Role
  gating is as before: approvers see only Approvals, tenant admins don't
  see Hosts. The sidebar foot shows identity, role and the live state. On
  narrow screens (≤ 860px) it becomes a sticky, horizontally scrolling top
  bar.
- **List pages** (`mgmt/ui/lists.go`): `/ui/deployments`, `/ui/hosts`
  (403 for a non-admin), `/ui/tenants`. They share the tables with the
  overview (layout.html `deptable`, `hosttable`, `tenanttable`). The
  overview's tiles now open these pages instead of jumping to anchors.
- **Breadcrumbs and page headers**: detail and logs pages have breadcrumbs
  (`crumbs` template func). Page-level actions (Logs, Open) are buttons at
  the right of the title.
- **Affordances** (`static/app.css`): buttons look pressable (bordered
  secondary, filled primary for Filter, Show and Approve, filled danger,
  and a ghost style for Clear). Links use the accent colour and are
  underlined in running text. External node addresses get a ↗. A row's
  name link is bold (`a.primary`). The per-row "logs" link is a small
  chip. The show/hide toggles and pagers look like controls. Visible
  `:focus-visible` rings, a skip link, and 32px controls throughout.

Research basis: most admin consoles use a vertical, grouped sidebar with
global identity and context in a corner. Links are for navigation and
buttons for actions. A real link in the row's primary cell is preferred
over making the whole row clickable, which breaks table semantics.

## Tests

- `go test ./mgmt/ui/`: ok. New tests: `TestNavSection`, `TestListPages`
  (current item, breadcrumbs, Logs button) and `TestNavByRole` (tenant
  admin without Hosts and refused at /ui/hosts; an approver sees only
  Approvals).
- `TestAuditFilters`: its "no plumbing note" check matched any `hid`
  substring, which the icons' `aria-hidden` broke. It now checks for the
  note's "Show them" link.
- `go test ./mgmt/ -run 'UI|Admin|Console|Browser'`: ok.
- `make changes-check`: ok (`changes/improve-mgmt-ui-ux-navigation.md`).
- Visual check: rendered against the fake API in a browser at 1440px and
  420px, in light mode.
- `make lint test`: **not run to completion locally**: `go vet ./...` hit ENOSPC (disk full; 89 GB Go build cache). CI runs it on the PR.

## Gaps / next

- No global search or ⌘K palette. Objects and audit have their own
  filters. A search box at the top of the sidebar is the natural next step.
- No pending-approvals count badge in the nav (it would cost a /v1 call on
  every page).
- Dark mode uses the same tokens but wasn't checked in a browser.
