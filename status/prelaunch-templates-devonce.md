Last update: 2026-12-12 18:45 PT. tw dev --once prints its smoke result as JSON (#874, one row).

## What changed

- `cmd/tw/dev.go`: the text output of `tw dev --once` printed the smoke
  result with `%v`, so the `mcp` template's recommended smoke test showed
  `map[method:initialize result:map[…]]`. It now prints one line of JSON
  (`cmd/tw/dev_smoketext.go`, HTML not escaped). `--json` is unchanged.

## Tests

- `go test ./cmd/tw -run TestDevSmokeTextIsJSON`: ok.
- Manual: `tw init x --template mcp && tw dev x --once --port 0` prints
  `tw dev · http://127.0.0.1:…/mcp → {"method":"initialize","result":{…},"status":200}`.
- `make lint`: ok. `make test`: ok (local; the mbp runner is out of disk).
- `make changes-check`: ok (no upgrade-relevant paths).
