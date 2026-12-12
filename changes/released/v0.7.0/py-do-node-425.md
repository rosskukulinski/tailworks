---
kind: feature
upgrade: []
---
Python Durable Objects can have a tailnet node of their own. List a Python
class in `tailnet.objects` with tags and each object gets a node, reachable
at its own MagicDNS name with the verified caller. Its egress leaves as the
workload node (plain-DO mode; `"egress": "object"` and `public` are refused
for Python). Create admission applies as for JavaScript: Python code
creates, spawns and kills objects through `tailnet()` in the python
template's `tailworks.py`, and `tw kill` refuses every later call
(`killed`), deletes the object's alarm and closes its WebSockets. The Python
side of a Python Worker with such a class runs with `disable_ctx_exports`
(`enable_ctx_exports` is refused for it). See
docs/python.md#objects-with-a-node.
