# gen.py <project> <outdir> [extra compat flags...]: a minimal workerd config
# serving a Python Worker (as hostd's tenant-py) on a socket.
import os, sys, json, shutil
proj, out = sys.argv[1], sys.argv[2]
extra = sys.argv[3:]
cfg = json.loads("\n".join(l for l in open(os.path.join(proj, "wrangler.jsonc")) if not l.strip().startswith("//")))
main = cfg["main"]
base = os.path.dirname(main)
flags = [f for f in cfg.get("compatibility_flags", []) if f != "python_dedicated_snapshot"] + extra
os.makedirs(out, exist_ok=True)
mods = []
def add(rel, src):
    dst = os.path.join(out, "m", rel)
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    shutil.copyfile(src, dst)
    ext = os.path.splitext(rel)[1]
    kind = "data" if rel.startswith("python_modules/") and ext != ".py" else {".py": "pythonModule", ".json": "json", ".txt": "text", ".html": "text", ".wasm": "wasm", ".js": "esModule", ".mjs": "esModule"}.get(ext, "data")
    mods.append((rel, kind))
add(os.path.basename(main), os.path.join(proj, main))
root = os.path.join(proj, base)
for d, _, fs in os.walk(root):
    for f in fs:
        p = os.path.join(d, f); rel = os.path.relpath(p, root)
        if rel != os.path.basename(main) and "python_modules" not in rel and "__pycache__" not in rel:
            add(rel, p)
pm = os.path.join(proj, base, "python_modules")
if not os.path.isdir(pm): pm = os.path.join(proj, "python_modules")
for d, _, fs in os.walk(pm):
    for f in fs:
        if "__pycache__" in d: continue
        p = os.path.join(d, f)
        add("python_modules/" + os.path.relpath(p, pm), p)
with open(os.path.join(out, "config.capnp"), "w") as c:
    c.write('using Workerd = import "/workerd/workerd.capnp";\nconst config :Workerd.Config = (\n  services = [(name = "main", worker = .w)],\n  sockets = [(name = "http", address = "127.0.0.1:%s", http = (), service = "main")],\n);\n' % os.environ.get("PORT", "18787"))
    c.write('const w :Workerd.Worker = (\n  compatibilityDate = "%s",\n  compatibilityFlags = [%s],\n  modules = [\n' % (cfg["compatibility_date"], ", ".join('"%s"' % f for f in flags)))
    for rel, kind in mods:
        c.write('    (name = "%s", %s = embed "m/%s"),\n' % (rel, kind, rel))
    c.write('  ],\n  bindings = [\n')
    for k, v in cfg.get("vars", {}).items():
        c.write('    (name = "%s", json = %s),\n' % (k, json.dumps(json.dumps(v))))
    c.write('  ],\n);\n')
print(len(mods), "modules", flags)
