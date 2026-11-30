---
kind: breaking
upgrade: [config-default]
---
`tw agent setup [dir]` and `tw agent remove [dir]`: a directory argument
installs (or removes) the skills in that project, so `tw agent setup .`
replaces `tw agent setup --scope project --dir .`. With no argument they
work in your home directory, as before. A directory that is your home
directory is refused (run them with no argument for that), and an argument
that isn't a directory says to use `--agent <id>` to choose agents.

The `--scope` and `--dir` flags are gone, with no deprecation period: a
script that passes either now fails with "flag provided but not defined".
Replace `--scope project --dir <dir>` with `<dir>`, `--scope project` with
`.`, and drop `--scope user`.
