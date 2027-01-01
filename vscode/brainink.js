// Shows lines of the editor in Brain Ink, the notebook, and helps it to show its lines here.
// It listens on brain-ink/code.sock in the runtime directory, one JSON object per line.
const fs = require("fs");
const net = require("net");
const os = require("os");
const path = require("path");
const { spawn } = require("child_process");

// runtimes lists where sockets can be. In WSL a program started from Windows may be told
// another directory than one started in a terminal, or none.
function runtimes(env = process.env, wsl = !!(env.WSL_DISTRO_NAME || env.WSL_INTEROP)) {
  const out = [env.XDG_RUNTIME_DIR];
  if (!out[0] || wsl) out.push(`/run/user/${process.getuid ? process.getuid() : 0}`, "/mnt/wslg/runtime-dir");
  const ours = (d) => { try { fs.accessSync(d, fs.constants.W_OK); return true; } catch { return false; } };
  return [...new Set(out.filter(Boolean))].filter(ours);
}

// nearest finds the line, from 0, at which text now starts: near where it is said to be.
function nearest(count, at, text, near) {
  if (!text || !text.length || text.join("").trim().length < 8) return near;
  let best = -1;
  for (let i = 0; i + text.length <= count; i++) {
    if ((best < 0 || Math.abs(i - near) < Math.abs(best - near)) && text.every((t, k) => at(i + k) === t)) best = i;
  }
  return best < 0 ? near : best;
}

const spot = ({ path: p, line, last }) => p + (line ? `:${line}` + (last > line ? `-${last}` : "") : "");

// starter is the command that opens Brain Ink, or hands over to the one that is running. From
// Windows it goes into WSL: into the distribution that the file is in, if it is in one.
function starter(q, platform = process.platform, home = os.homedir()) {
  if (platform !== "win32") {
    const own = path.join(home, ".local/bin/brain-ink-launch");
    return [fs.existsSync(own) ? own : "brain-ink-launch", [spot(q)]];
  }
  const m = /^\\\\(?:wsl\.localhost|wsl\$)\\([^\\]+)(\\.*)$/i.exec(q.path);
  const at = m ? { ...q, path: m[2].replace(/\\/g, "/") } : q; // it understands C:\ by itself
  const run = 'p="$HOME/.local/bin/brain-ink-launch"; [ -x "$p" ] || p=brain-ink-launch; exec "$p" "$0"';
  return ["wsl.exe", [...(m ? ["-d", m[1]] : []), "-e", "bash", "-lc", run, spot(at)]];
}

function send(sock, q, ms = 3000) {
  return new Promise((ok, no) => {
    const c = net.connect(sock);
    let buf = "";
    c.setEncoding("utf8");
    c.setTimeout(ms, () => c.destroy(new Error("Brain Ink did not answer")));
    c.on("connect", () => c.write(JSON.stringify(q) + "\n"));
    c.on("data", (d) => {
      buf += d;
      if (!buf.includes("\n")) return;
      c.destroy();
      try { ok(JSON.parse(buf.split("\n")[0])); } catch (e) { no(e); }
    });
    c.on("error", no);
    c.on("close", () => no(new Error("Brain Ink closed the connection")));
  });
}

async function open(q) {
  if (process.platform !== "win32") {
    for (const d of runtimes()) {
      let r;
      try { r = await send(path.join(d, "brain-ink", "code.sock"), { op: "open", ...q }); } catch (e) {
        if (e.code === "ENOENT" || e.code === "ECONNREFUSED") continue; // it is not running
        throw e;
      }
      if (r.error) throw new Error(r.error);
      return;
    }
  }
  const [program, args] = starter(q);
  await new Promise((ok, no) => {
    const p = spawn(program, args, { detached: true, stdio: "ignore", windowsHide: true });
    p.on("error", (e) => no(e.code === "ENOENT" ? new Error(`${program} was not found, so Brain Ink can't be started`) : e));
    // One that starts stays; one that can't ends at once.
    p.on("exit", (code) => (code ? no(new Error(`Brain Ink could not be started (${program} ended with ${code})`)) : ok()));
    setTimeout(ok, 1500);
    p.unref();
  });
}

module.exports = { runtimes, nearest, starter, spot, open };
