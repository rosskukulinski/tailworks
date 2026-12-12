Last update: 2026-12-12. `tw doctor`'s npm microVM guest fix is pasteable.

## Fix

`npmGuestProblem` (`cmd/tw/npm_vm.go`) gave its fix as
`<npm install …>   then tw down && tw up`. Pasted into a shell, npm took
`then`, `tw` and `down` as package names; `tw@0.1.2` on the registry
collides with the tailworks `tw` bin, so npm failed with `EEXIST` and rolled
back. The fix is now `<npm install …> && tw down && tw up`.

## Tests

See the PR body.
