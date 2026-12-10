# vzcfg.py <configdir>: writes <configdir>/vz.capnp: the Python worker
# behind a JS front on the guest ingress (*:8080, cf blob header), the
# front answering guestd's /_tw/admin health check, as hostd's front does.
import os, sys
d = sys.argv[1]
src = open(os.path.join(d, "config.capnp")).read()
body = src[src.index("const w :Workerd.Worker"):]
front = '''export default {
  fetch(req, env) {
    if (new URL(req.url).pathname === "/_tw/admin") return new Response("ok");
    return env.PY.fetch(req);
  },
};
'''
open(os.path.join(d, "front.js"), "w").write(front)
open(os.path.join(d, "vz.capnp"), "w").write('''using Workerd = import "/workerd/workerd.capnp";
const config :Workerd.Config = (
  services = [(name = "main", worker = .front), (name = "py", worker = .w)],
  sockets = [(name = "in", address = "*:8080", service = "main", http = (cfBlobHeader = "x-tw-cf"))],
);
const front :Workerd.Worker = (
  compatibilityDate = "2026-04-01",
  modules = [(name = "front.js", esModule = embed "front.js")],
  bindings = [(name = "PY", service = "py")],
);
''' + body)
