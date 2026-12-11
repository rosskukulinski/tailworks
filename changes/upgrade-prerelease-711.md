---
kind: fix
upgrade: []
---
`tw upgrade <version>` and `tw upgrade fleet <version>` keep a prerelease
suffix: `tw upgrade 0.6.0-rc.1 --plan` now plans 0.6.0-rc.1 (on an npm
install, `npm install -g tailworks@0.6.0-rc.1`) instead of 0.6.0.
