# save.py <configdir> <port> <outdir> <flag> [workerd args...]: start workerd
# with --python-snapshot-dir <outdir> <flag>, wait for the listener (and
# the snapshot file), stop it by PID; prints elapsed ms and file sizes.
import os, sys, time, subprocess, socket, signal
cfgdir, port, outdir, flag = sys.argv[1:5]
extra = sys.argv[5:]
W = os.environ.get("WORKERD") or os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", "node_modules", ".bin", "workerd"))
os.makedirs(outdir, exist_ok=True)
t0 = time.monotonic()
p = subprocess.Popen([W, "serve", "config.capnp", "--experimental", "-s", "http=127.0.0.1:" + port,
                      "--python-snapshot-dir", os.path.abspath(outdir), flag] + extra,
                     cwd=cfgdir, stdout=open(os.path.join(cfgdir, "save.log"), "w"), stderr=subprocess.STDOUT)
up = None
while time.monotonic() - t0 < 120 and p.poll() is None:
    try:
        socket.create_connection(("127.0.0.1", int(port)), timeout=1).close()
        up = time.monotonic()
        break
    except OSError:
        time.sleep(0.02)
time.sleep(1)
code = p.poll()
if code is None:
    p.send_signal(signal.SIGTERM)
    try:
        p.wait(10)
    except subprocess.TimeoutExpired:
        p.kill()
print("exit_before_kill=%s listening_ms=%s files=%s" % (code, None if up is None else round((up - t0) * 1000),
      [(f, os.path.getsize(os.path.join(outdir, f))) for f in os.listdir(outdir)]))
