// The bridge as swoop meets it, over its socket, with a VS Code that only has terminals.
const test = require("node:test");
const assert = require("node:assert");
const fs = require("fs"), net = require("net"), os = require("os"), path = require("path");
const Module = require("module");

const none = () => ({ dispose() {} });
const terminal = (pid) => ({ processId: Promise.resolve(pid), typed: [], show() { win.activeTerminal = this; }, sendText(s) { this.typed.push(s); } });
const win = { terminals: [], state: { focused: true }, tabGroups: { all: [] }, onDidChangeWindowState: none,
  createTerminal() { const t = terminal(900 + this.terminals.length); this.terminals.push(t); return t; } };
const vscode = { window: win, workspace: { workspaceFolders: [], onDidCloseTextDocument: none, textDocuments: [] }, languages: { getDiagnostics: () => [] } };
const load = Module._load;
Module._load = function (name, ...rest) { return name === "vscode" ? vscode : load.call(this, name, ...rest); };

test("never types into the terminal that swoop runs in", { skip: process.platform === "win32" }, async (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "swoop-"));
  process.env.XDG_RUNTIME_DIR = dir;
  const ctx = { subscriptions: [] };
  require("./extension.js").activate(ctx);
  const file = path.join(dir, "swoop-code", `${process.pid}.sock`);
  while (!fs.existsSync(file)) await new Promise((r) => setTimeout(r, 5));
  const c = net.connect(file);
  t.after(() => {
    c.destroy();
    ctx.subscriptions.forEach((s) => s.dispose());
    fs.rmSync(dir, { recursive: true });
  });
  const ask = (q) => new Promise((ok) => { c.once("data", (d) => ok(JSON.parse(d))); c.write(JSON.stringify(q) + "\n"); });
  const swoops = terminal(20), users = terminal(30);
  win.terminals.push(swoops, users);
  win.activeTerminal = swoops;
  await ask({ op: "terminal", text: "ls", own: [10, 20, 5] });
  const spare = win.activeTerminal;
  assert.deepEqual([swoops.typed, users.typed, spare.typed], [[], [], ["ls"]]);
  win.activeTerminal = swoops; // the user went back to it
  await ask({ op: "terminal", text: "pwd", own: [10, 20, 5] });
  assert.deepEqual([swoops.typed, spare.typed, win.terminals.length], [[], ["ls", "pwd"], 3]);
  win.activeTerminal = users; // any other is fine
  await ask({ op: "terminal", text: "id", own: [10, 20, 5] });
  assert.deepEqual(users.typed, ["id"]);
  await ask({ op: "terminal", text: "ls >/dev/null", own: [] }); // loses nothing
  assert.equal(users.typed.at(-1), "ls >/dev/null");
  assert.match((await ask({ op: "terminal", text: "ls >/dev/null; rm x", own: [] })).text, /NOT run/);
  assert.equal((await ask({ op: "confirm" })).text, "running");
  assert.match((await ask({ op: "confirm" })).error, /nothing is waiting/);
  await ask({ op: "terminal", text: "ls > notes.txt", own: [] });
  t.mock.timers.enable({ apis: ["Date"], now: Date.now() + 6 * 60_000 });
  assert.match((await ask({ op: "confirm" })).error, /nothing is waiting/);
});
