// e2e/dataplane routing loop (#778): GET /tcp/<room>?c=<conn> makes the Tun
// object open an outbound TCP tunnel (connect()) to the harness's peer
// (env.PEER, host:port on the tailnet) and keep it open for as long as the
// response streams. On the tunnel the object first sends a hello line
// {c, host, epoch, ver, boot}, then answers each line {s} from the peer with
// {c, s, host, epoch, ver, boot}: the object's host and lease epoch, so a
// copy past its fence is caught answering on a tunnel that was already
// open (#769). It also writes {c, p, t, host, epoch, ...} on its own every
// 200 ms (t: Date.now() when written). Without c: {host, epoch, ver, boot,
// tunnels}.
import { DurableObject } from "cloudflare:workers";
import { connect } from "cloudflare:sockets";

async function ident(ctx, env) {
  let s = {};
  try {
    s = await ctx.tailnet.self();
  } catch (e) {
    s = { error: String(e?.message ?? e) };
  }
  const hostname = s.hostname ?? "";
  return { host: hostname.split("-")[0], epoch: s.epoch ?? 0, ver: env.VER };
}

export class Tun extends DurableObject {
  constructor(ctx, env) {
    super(ctx, env);
    this.boot = crypto.randomUUID();
    this.tunnels = 0;
    // The copy's ident, once per boot and before any event (see rt-ws).
    ctx.blockConcurrencyWhile(async () => {
      this.id = await ident(ctx, env);
    });
  }
  async fetch(req) {
    const c = new URL(req.url).searchParams.get("c");
    if (!c) return Response.json({ ...this.id, boot: this.boot, tunnels: this.tunnels });
    const [host, port] = this.env.PEER.split(":");
    const sock = connect({ hostname: host, port: Number(port) });
    const enc = new TextEncoder();
    const w = sock.writable.getWriter();
    const out = new TransformStream();
    const ow = out.writable.getWriter();
    const line = (m) => enc.encode(JSON.stringify({ c, ...m, ...this.id, boot: this.boot }) + "\n");
    // The pump runs as long as the tunnel is open, and the response body
    // streams until then, which keeps the request (and the object) alive.
    let open = true;
    // The object also writes on its own: a short line {c, p, t, host, epoch}
    // every second (t: when it wrote it). Bytes written while hostd is
    // stopped wait in the tunnel, and must not go out once the copy is past
    // its fence (#769). Short and slow, so a minute of them fits the local
    // socket buffers (a full buffer would stop the writes, and with them
    // the evidence, partway through a stall).
    const push = async () => {
      for (let p = 1; open; p++) {
        await new Promise((r) => setTimeout(r, 1000));
        if (!open) break;
        const { host, epoch } = this.id;
        await w.write(enc.encode(JSON.stringify({ c, p, t: Date.now(), host, epoch }) + "\n"));
      }
    };
    const pump = async () => {
      this.tunnels++;
      try {
        await sock.opened;
        await w.write(line({}));
        await ow.write(enc.encode("open\n"));
        push().catch(() => {});
        const dec = new TextDecoder();
        let buf = "";
        for await (const chunk of sock.readable) {
          buf += dec.decode(chunk, { stream: true });
          let i;
          while ((i = buf.indexOf("\n")) >= 0) {
            const l = buf.slice(0, i);
            buf = buf.slice(i + 1);
            let s = -1;
            try {
              s = JSON.parse(l).s;
            } catch {}
            await w.write(line({ s }));
          }
        }
        await ow.write(enc.encode("eof\n"));
      } catch (e) {
        await ow.write(enc.encode("error " + String(e?.message ?? e) + "\n")).catch(() => {});
      } finally {
        open = false;
        this.tunnels--;
        sock.close().catch(() => {});
        ow.close().catch(() => {});
      }
    };
    this.ctx.waitUntil(pump());
    return new Response(out.readable, { headers: { "content-type": "text/plain" } });
  }
}

export default {
  async fetch(req, env) {
    const [, tcp, room] = new URL(req.url).pathname.split("/");
    if (tcp !== "tcp" || !room) return Response.json({ error: "want /tcp/<room>" }, { status: 404 });
    return env.TUN.getByName(room).fetch(req);
  },
};
