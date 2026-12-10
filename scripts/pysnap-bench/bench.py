# bench.py <configdir> <port> <runs> [workerd args...]
# Starts workerd (by PID only), times start -> first 200 on /hi/tailnet,
# records RSS (KiB) after the first request and after 20 more, stops it.
import os, sys, time, subprocess, urllib.request, statistics, json, signal

cfgdir, port, runs = sys.argv[1], sys.argv[2], int(sys.argv[3])
extra = sys.argv[4:]
W = os.environ.get("WORKERD") or os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", "node_modules", ".bin", "workerd"))
PATH = os.environ.get("PROBE", "/hi/tailnet")

def rss(pid):
    out = subprocess.run(["ps", "-o", "rss=", "-p", str(pid)], capture_output=True, text=True).stdout.strip()
    return int(out) if out else 0

res = []
for i in range(runs):
    log = open(os.path.join(cfgdir, "run.log"), "w")
    t0 = time.monotonic()
    p = subprocess.Popen([W, "serve", "config.capnp", "--experimental", "-s", "http=127.0.0.1:" + port] + extra,
                         cwd=cfgdir, stdout=log, stderr=subprocess.STDOUT)
    ok = False
    while time.monotonic() - t0 < 60:
        if p.poll() is not None:
            break
        try:
            with urllib.request.urlopen("http://127.0.0.1:%s%s" % (port, PATH), timeout=30) as r:
                if r.status == 200:
                    ok = True
                    break
        except Exception:
            time.sleep(0.02)
    t1 = time.monotonic()
    r1 = rss(p.pid)
    for _ in range(20):
        try:
            urllib.request.urlopen("http://127.0.0.1:%s%s" % (port, PATH), timeout=10).read()
        except Exception:
            pass
    r2 = rss(p.pid)
    if p.poll() is None:
        p.send_signal(signal.SIGKILL)
    p.wait()
    log.close()
    res.append({"ok": ok, "ms": round((t1 - t0) * 1000), "rss1": r1 // 1024, "rss2": r2 // 1024})
    print(json.dumps(res[-1]), flush=True)
oks = [r for r in res if r["ok"]]
if oks:
    print("MEDIAN ms=%d rss_first=%d MiB rss_after=%d MiB (n=%d/%d) load=%s" % (
        statistics.median(r["ms"] for r in oks), statistics.median(r["rss1"] for r in oks),
        statistics.median(r["rss2"] for r in oks), len(oks), len(res), os.getloadavg()))
