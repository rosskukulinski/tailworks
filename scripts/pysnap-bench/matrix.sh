#!/bin/bash
# matrix.sh <port> <runs> <cfg:mode>...: bench.py per case; mode is none or a
# snapshot dir, both relative to the current dir (where gen.py wrote the
# configs). PYODIDE: the bundle dir; PROBE: the path; WORKERD: the binary.
# Issue #426, docs/design/adr/058-python-snapshots.md.

here=$(cd "$(dirname "$0")" && pwd)
P=${PYODIDE:?the Pyodide bundle dir}
port=$1 runs=$2
shift 2
for s in "$@"; do
	cfg=${s%%:*} mode=${s#*:}
	X=()
	[ "$mode" != none ] && X=(--python-snapshot-dir "$PWD/$mode" --python-load-snapshot snapshot.bin)
	echo "== $cfg $mode load=$(sysctl -n vm.loadavg 2>/dev/null || cat /proc/loadavg)"
	python3 -I "$here/bench.py" "$cfg" "$port" "$runs" --pyodide-bundle-disk-cache-dir "$P" "${X[@]}" | tail -1
done
