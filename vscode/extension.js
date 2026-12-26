// Serves one JSON request per line on a private unix socket. swoop is the only client.
// Everything here works on the editor's own model of the code, so it is exact, does not
// depend on Vim mode or on what is visible, and every change can be undone with ctrl+z.
const vscode = require("vscode");
const fs = require("fs");
const net = require("net");
const path = require("path");
const crypto = require("crypto");
const { execFile } = require("child_process");
const { dictate, continues, ended } = require("./dictate.js");

const seen = new Map(); // document -> version swoop last saw, so it never edits stale lines
let lastFocus = 0;

const folders = () => (vscode.workspace.workspaceFolders || []).filter((f) => f.uri.scheme === "file");
const rel = (uri) => vscode.workspace.asRelativePath(uri, folders().length > 1);
const plain = (s) => s.toLowerCase().replace(/[^a-z0-9]/g, "");

function editor() {
  const e = vscode.window.activeTextEditor;
  if (!e) throw new Error("no file is open in the editor");
  return e;
}

// Files that hold credentials are never read out, only named.
const secretFile = (p) => /(^|[\\/])(\.env(\..*)?|\.netrc|\.npmrc|\.pypirc|id_(rsa|dsa|ecdsa|ed25519)|credentials(\.json)?|secrets?\.(json|ya?ml|toml))$|\.(pem|key|p12|pfx|jks|keystore|kdbx)$/i.test(p) && !/\.(example|sample|template)$/i.test(p);

function numbered(doc, from, to) {
  const out = [];
  for (let i = Math.max(0, from); i <= Math.min(doc.lineCount - 1, to); i++) {
    const t = doc.lineAt(i).text;
    out.push(`${i + 1}\t${t.length > 300 ? t.slice(0, 300) + "…" : t}`);
  }
  return out.join("\n");
}

// Names worth telling the speech recogniser about, nearest and most frequent first.
function names(doc) {
  if (secretFile(doc.uri.path)) return [];
  const count = new Map();
  const text = doc.getText().slice(0, 200000);
  for (const [w] of text.matchAll(/[A-Za-z_][A-Za-z0-9_]{2,40}/g)) count.set(w, (count.get(w) || 0) + 1);
  return [...count].sort((a, b) => b[1] - a[1]).slice(0, 150).map(([w]) => w);
}

function context() {
  const c = { focused: vscode.window.state.focused, at: lastFocus, folders: folders().map((f) => f.uri.fsPath) };
  const e = vscode.window.activeTextEditor;
  if (!e) return c;
  const doc = e.document, pos = e.selection.active;
  seen.set(doc, doc.version);
  c.file = doc.uri.scheme === "file" ? rel(doc.uri) : doc.uri.toString(true);
  c.lang = doc.languageId;
  c.line = pos.line + 1;
  c.col = pos.character + 1;
  c.lines = doc.lineCount;
  c.dirty = doc.isDirty;
  c.indent = e.options.insertSpaces ? `${e.options.tabSize} spaces` : "tabs";
  if (!e.selection.isEmpty) c.selected = [e.selection.start.line + 1, e.selection.end.line + 1];
  // A small file goes whole; otherwise the surroundings of the cursor.
  if (secretFile(doc.uri.path)) { c.text = "(this file holds secrets, so its contents are withheld)"; return c; }
  c.text = doc.lineCount <= 120 ? numbered(doc, 0, 120) : numbered(doc, pos.line - 40, pos.line + 40);
  c.names = names(doc);
  c.tabs = vscode.window.tabGroups.all.flatMap((g) => g.tabs).map((t) => t.input && t.input.uri).filter(Boolean).slice(0, 12).map(rel);
  c.problems = vscode.languages.getDiagnostics(doc.uri).filter((d) => d.severity === vscode.DiagnosticSeverity.Error)
    .slice(0, 5).map((d) => `line ${d.range.start.line + 1}: ${d.message.split("\n")[0].slice(0, 160)}`);
  return c;
}

// inside resolves a path within the open folders, following links, or refuses.
function inside(p) {
  if (!folders().length) throw new Error("no folder is open in VS Code");
  for (const f of folders()) {
    const root = fs.realpathSync(f.uri.fsPath);
    let full = path.resolve(root, p);
    if (folders().length > 1 && p.split("/")[0] === f.name) full = path.resolve(root, p.split("/").slice(1).join("/"));
    let dir = full, rest = "";
    while (!fs.existsSync(dir)) { rest = path.join(path.basename(dir), rest); dir = path.dirname(dir); }
    const real = path.join(fs.realpathSync(dir), rest).replace(/\/$/, "");
    if (real === root || real.startsWith(root + path.sep)) return real;
  }
  throw new Error(`${p} is outside the open folder`);
}

async function find(query) {
  const all = await vscode.workspace.findFiles("**/*", "**/{node_modules,.git,dist,build,out,target,.venv,__pycache__,vendor}/**", 20000);
  const q = plain(query);
  const score = (u) => {
    const r = rel(u), base = plain(path.basename(r)), stem = plain(path.parse(r).name);
    if (r === query) return 0;
    if (base === q || stem === q) return 1;
    if (plain(r).endsWith(q)) return 2;
    if (base.includes(q)) return 3;
    if (plain(r).includes(q)) return 4;
    return 9;
  };
  return all.map((u) => [score(u), u]).filter(([s]) => s < 9)
    .sort((a, b) => a[0] - b[0] || rel(a[1]).length - rel(b[1]).length);
}

async function show(uri, line) {
  const e = await vscode.window.showTextDocument(uri, { preview: false });
  if (line) jump(e, line);
  return e;
}

function jump(e, line, char) {
  const l = Math.min(Math.max(1, line), e.document.lineCount) - 1;
  const p = new vscode.Position(l, char ?? e.document.lineAt(l).firstNonWhitespaceCharacterIndex);
  e.selection = new vscode.Selection(p, p);
  e.revealRange(new vscode.Range(p, p), vscode.TextEditorRevealType.InCenterIfOutsideViewport);
}

function ripgrep(query, cwd) {
  const dirs = ["node_modules.asar.unpacked", "node_modules"].map((d) => path.join(vscode.env.appRoot, d));
  const bin = dirs.flatMap((d) => ["@vscode/ripgrep/bin/rg", "@vscode/ripgrep-universal/bin/linux-x64/rg"].map((p) => path.join(d, p))).find((f) => fs.existsSync(f)) || "rg";
  return new Promise((ok, no) => {
    execFile(bin, ["--line-number", "--no-heading", "--color=never", "--smart-case", "--fixed-strings", "--max-columns=200", "--max-count=5", "--", query, "."],
      { cwd, timeout: 4000, maxBuffer: 1 << 22 }, (err, out) => (err && err.code !== 1 && !out ? no(new Error("search failed: " + err.message)) : ok(out)));
  });
}

const commands = {
  save: "workbench.action.files.save", save_all: "workbench.action.files.saveAll", undo: "undo", redo: "redo",
  format: "editor.action.formatDocument", comment: "editor.action.commentLine", fold_all: "editor.foldAll", unfold_all: "editor.unfoldAll",
  close_tab: "workbench.action.closeActiveEditor", next_tab: "workbench.action.nextEditor", previous_tab: "workbench.action.previousEditor",
  back: "workbench.action.navigateBack", forward: "workbench.action.navigateForward", split: "workbench.action.splitEditor",
  definition: "editor.action.revealDefinition", references: "editor.action.goToReferences", quick_fix: "editor.action.quickFix",
  organize_imports: "editor.action.organizeImports", next_problem: "editor.action.marker.next", problems: "workbench.actions.view.problems",
  explorer: "workbench.view.explorer", sidebar: "workbench.action.toggleSidebarVisibility", hide_sidebar: "workbench.action.closeSidebar", source_control: "workbench.view.scm",
  terminal: "workbench.action.terminal.toggleTerminal", run: "workbench.action.debug.run", debug: "workbench.action.debug.start",
  copy: "editor.action.clipboardCopyAction", cut: "editor.action.clipboardCutAction", paste: "editor.action.clipboardPasteAction",
  select_all: "editor.action.selectAll", select_line: "expandLineSelection", select_more: "editor.action.smartSelect.expand", select_less: "editor.action.smartSelect.shrink",
  next_match: "editor.action.addSelectionToNextFindMatch", duplicate_line: "editor.action.copyLinesDownAction", delete_line: "editor.action.deleteLines",
  move_line_up: "editor.action.moveLinesUpAction", move_line_down: "editor.action.moveLinesDownAction", indent: "editor.action.indentLines", outdent: "editor.action.outdentLines",
  line_below: "editor.action.insertLineAfter", line_above: "editor.action.insertLineBefore", join_lines: "editor.action.joinLines",
  suggest: "editor.action.triggerSuggest", accept: "acceptSelectedSuggestion", accept_inline: "editor.action.inlineSuggest.commit", next_suggestion: "selectNextSuggestion", previous_suggestion: "selectPrevSuggestion", dismiss: "hideSuggestWidget",
  hover: "editor.action.showHover", implementation: "editor.action.goToImplementation", outline: "outline.focus", focus_editor: "workbench.action.focusActiveEditorGroup",
  up: "cursorUp", down: "cursorDown", left: "cursorLeft", right: "cursorRight", word_left: "cursorWordLeft", word_right: "cursorWordEndRight", line_start: "cursorHome", line_end: "cursorEnd", file_start: "cursorTop", file_end: "cursorBottom",
  delete_word: "deleteWordLeft", delete_right: "deleteRight", delete_left: "deleteLeft", bracket: "editor.action.jumpToBracket", page_up: "cursorPageUp", page_down: "cursorPageDown",
  close_all: "workbench.action.closeAllEditors", reopen_tab: "workbench.action.reopenClosedEditor", new_file: "workbench.action.files.newUntitledFile", other_group: "workbench.action.focusNextGroup", bigger: "workbench.action.zoomIn", smaller: "workbench.action.zoomOut",
  step_over: "workbench.action.debug.stepOver", step_into: "workbench.action.debug.stepInto", step_out: "workbench.action.debug.stepOut", continue: "workbench.action.debug.continue", run_tests: "testing.runAll", run_test_here: "testing.runAtCursor",
  stop: "workbench.action.debug.stop", breakpoint: "editor.debug.action.toggleBreakpoint", zen: "workbench.action.toggleZenMode",
};

// Where dictation goes on. The cursor alone does not say: in Vim's normal mode it is pushed
// back onto the last character, which after "fmt." would be in front of the dot.
let caret = null;

function place(e) {
  const doc = e.document, at = e.selection.active, end = doc.lineAt(at.line).text.length;
  if (caret && caret.doc === doc && caret.version === doc.version && Math.abs(doc.offsetAt(at) - caret.offset) <= 1) return doc.positionAt(caret.offset);
  const normal = e.options.cursorStyle === vscode.TextEditorCursorStyle.Block;
  return normal && end > 0 && at.character === end - 1 && doc.lineAt(at.line).text.trim() ? new vscode.Position(at.line, end) : at;
}

// Members of things whose language server is missing or still starting.
const staple = {
  java: { "System.": "out err in", "System.out.": "println() print() printf()", "Math.": "max() min() abs() sqrt() pow() random() floor()" },
  go: { "fmt.": "Println() Printf() Print() Sprintf() Errorf() Sprint() Fprintf() Fprintln()", "os.": "Args Exit() Getenv() ReadFile() WriteFile() Open()", "strings.": "Split() Join() Contains() TrimSpace() HasPrefix() ToLower() ToUpper()" },
  python: { "os.": "path environ getenv() listdir()", "json.": "loads() dumps() load() dump()" },
};

const receiver = (s) => (/[\w$][\w$.]*\.$/.exec(s) || [""])[0];

// known lists members without asking anyone: the staples, and those used in this file.
function known(doc, text) {
  const r = receiver(text), out = new Map();
  if (!r) return [];
  for (const m of ((staple[doc.languageId] || {})[r] || "").split(" ").filter(Boolean)) out.set(m.replace("()", ""), m.endsWith("()"));
  for (const m of doc.getText().slice(0, 300000).matchAll(new RegExp(`(?<![\\w$.])${r.replace(/[.$]/g, "\\$&")}([A-Za-z_]\\w*)(\\()?`, "g"))) out.set(m[1], !!m[2]);
  return [...out].map(([name, call]) => ({ name, call }));
}

async function offers(doc, at, text) {
  const late = new Promise((ok) => setTimeout(ok, 900));
  const list = await Promise.race([vscode.commands.executeCommand("vscode.executeCompletionItemProvider", doc.uri, at, text.endsWith(".") ? "." : undefined), late]);
  const K = vscode.CompletionItemKind, calls = [K.Function, K.Method, K.Constructor];
  const out = [];
  for (const it of (list && list.items) || []) {
    if (it.kind === K.Text || it.kind === K.Snippet || it.kind === K.Keyword) continue;
    const name = /^[\w$]+/.exec(typeof it.label === "string" ? it.label : it.label.label);
    if (name) out.push({ name: name[0], call: calls.includes(it.kind) });
  }
  return out;
}

// situation describes the place of dictation to the parser.
function situation(e, at) {
  const doc = e.document, line = doc.lineAt(at.line).text, before = line.slice(0, at.character), rest = line.slice(at.character);
  const after = /\.$/.test(before) && receiver(before) ? "." : /\($/.test(before) ? "(" : "";
  return { before, rest, after, start: after === "." ? receiver(before) : after ? before.trimStart() : "", statement: !before.trim() };
}

let ghost, ghostTurn = 0;
function clearGhost() { ghostTurn++; if (ghost) for (const e of vscode.window.visibleTextEditors) e.setDecorations(ghost, []); }

let pending = null, held = 0; // a command that waits for "run it", and since when
const risky = /\b(rm|rmdir|shred|dd|mkfs\S*|fdisk|sudo|doas|pkexec|shutdown|reboot|poweroff|truncate|killall|pkill)\b|\bgit\s+(.*\s)?(push|reset|clean|rebase|checkout\s+(--|\.)|restore|branch\s+-D|stash\s+(drop|clear))\b|\b(publish|deploy|destroy|drop\s+(table|database))\b|--force|--hard|(^|[^0-9&>])>(?!>|\s*\/dev\/null\b)|\|\s*(sh|bash|zsh|python3?|node)\b|\beval\b|\$\(|`|\b(printenv|env)\s*($|\|)|\.env\b|id_(rsa|ed25519)/i;

const ops = {
  context: async () => "",

  // preview shows, in grey, what the words so far would become. It changes nothing.
  async preview({ said, force }) {
    clearGhost();
    const e = vscode.window.activeTextEditor, turn = ghostTurn;
    if (!e || !said) return "";
    const doc = e.document, at = place(e), s = situation(e, at);
    const r = await dictate(said, { ...s, lang: doc.languageId, names: names(doc), force, complete: async (p) => known(doc, p) });
    if (turn !== ghostTurn || !r.text || !(r.sure || force || r.stuck)) return "";
    const first = r.text.replace("$0", "").split("\n"), show = first[0].replace(/\t/g, "  ") + (first.length > 1 ? " …" : "");
    ghost ||= vscode.window.createTextEditorDecorationType({ after: { color: new vscode.ThemeColor("editorGhostText.foreground"), fontStyle: "italic" } });
    e.setDecorations(ghost, [{ range: new vscode.Range(at, at), renderOptions: { after: { contentText: show } } }]);
    return show;
  },

  // dictate writes spoken code, or changes nothing and says it is unsure. said lists what
  // each recogniser heard. The language server is asked in place, so the start of a line
  // appears while the rest is worked out; one undo takes all of it back.
  async dictate({ said, force }) {
    clearGhost();
    const e = editor(), doc = e.document;
    if (secretFile(doc.uri.path)) throw new Error("unsure: a file of secrets");
    const picked = e.selection.isEmpty ? null : e.selection;
    let at = picked ? picked.start : place(e);
    const s = picked ? { before: "", rest: "", after: "", start: "", statement: false } : situation(e, at);
    const unit = e.options.insertSpaces ? " ".repeat(Number(e.options.tabSize) || 4) : "\t";
    const eol = doc.eol === vscode.EndOfLine.CRLF ? "\r\n" : "\n";
    const opens = (l) => (doc.languageId === "python" ? /:\s*$/ : /[{(\[]\s*$/).test(l);
    if (!picked && s.statement && /^[)}\]]+[;,]?\s*$/.test(s.rest)) { // on a closing bracket: go on after it
      s.before += s.rest; s.rest = ""; s.statement = false;
      at = doc.lineAt(at.line).range.end;
    }
    let indent = /^\s*/.exec(doc.lineAt(at.line).text)[0], head = "", tail = "";
    if (!picked && s.statement && s.rest.trim()) { // on existing code: a line of its own above it
      at = new vscode.Position(at.line, 0);
      head = indent; tail = eol;
    } else if (!picked && !s.after && !s.rest.trim() && !continues(said.find(Boolean) || "") && (opens(s.before) || /^\s*(\/\/|#)/.test(s.before) || ended(doc.languageId, s.before, said.find(Boolean) || ""))) { // after finished code: the next line
      if (opens(s.before)) indent += unit;
      head = eol + indent; s.statement = true;
    } else if (!picked && s.statement && !s.before) { // on an empty line: in line with the code before it
      for (let i = at.line - 1; i >= 0; i--) {
        const l = doc.lineAt(i).text;
        if (l.trim()) { indent = head = /^\s*/.exec(l)[0] + (opens(l) ? unit : ""); break; }
      }
    }
    const from = doc.offsetAt(at), dirty = doc.isDirty, original = doc.getText(picked || new vscode.Range(at, at));
    let now = original, touched = false;
    const put = async (text, last) => {
      if (text === now && !last) return;
      const range = new vscode.Range(doc.positionAt(from), doc.positionAt(from + now.length));
      if (!(await e.edit((b) => b.replace(range, text), { undoStopBefore: !touched, undoStopAfter: !!last }))) throw new Error("VS Code refused the edit");
      touched = true; now = text;
    };
    s.carry = !s.statement && !s.after && /[\w")\]]\s*$/.test(s.before);
    const cache = new Map();
    const complete = async (p) => {
      if (cache.has(p)) return cache.get(p);
      let text = s.start && p.startsWith(s.start) ? p.slice(s.start.length) : p;
      if (/\n/.test(text)) return [];
      text = head + text + tail;
      await put(text);
      const pos = doc.positionAt(from + text.length - tail.length);
      let list = await offers(doc, pos, p);
      if (receiver(p)) { const have = new Set(list.map((c) => c.name)); list = [...list, ...known(doc, p).filter((c) => !have.has(c.name))]; }
      cache.set(p, list);
      return list;
    };
    const body = doc.getText().slice(0, 100000);
    const ctx = { ...s, lang: doc.languageId, names: names(doc), force, complete, semi: !/script/.test(doc.languageId) || doc.lineCount < 3 || /;\s*$/m.test(body), statement: s.statement };
    let r, stuck;
    try {
      for (const words of said.filter(Boolean)) {
        r = await dictate(words, ctx);
        if (r.sure) break;
        stuck ||= r.stuck;
      }
      if (!r || !r.sure) {
        // "fmt dot" and a name it does not have: let the editor list what there is.
        const ask = stuck && !s.after && stuck.rest.split(" ").length <= 3 && !/^(go|py|js|ts|tsx|jsx|java|md|json|txt|html|css|ya?ml|toml|c|h|rs|sh)$/i.test(stuck.rest);
        if (!ask) throw new Error("unsure: " + ((r && r.why) || "nothing said"));
        r = { text: stuck.out };
      }
    } catch (err) {
      if (touched) {
        await vscode.commands.executeCommand("undo");
        if (doc.getText(new vscode.Range(doc.positionAt(from), doc.positionAt(from + original.length))) !== original || doc.isDirty !== dirty) await put(original, true).catch(() => {});
      }
      throw err;
    }
    let text = r.text;
    // Saying the bracket that is already there steps over it.
    if (!picked && /^[)\]};"]/.test(text) && s.rest[0] === text[0]) { await put(""); caret = { doc, version: doc.version, offset: from + 1 }; const p = doc.positionAt(from + 1); e.selection = new vscode.Selection(p, p); text = text.slice(1); if (!text) return "moved past " + s.rest[0]; at = p; }
    text = text.split("\n").map((l, i) => (i ? indent : "") + l.replace(/^\t+/, (t) => unit.repeat(t.length))).join(eol);
    if (!head && s.carry && !/\s$/.test(s.before) && /^([\w"]|[^\w\s.,;()[\]{}"]+ )/.test(text)) head = " ";
    text = head + text + tail;
    let hole = text.indexOf("$0");
    if (hole < 0) hole = text.length - tail.length;
    text = text.replace("$0", "");
    const base = doc.offsetAt(at);
    if (base !== from) { await e.edit((b) => b.insert(at, text)); } else await put(text, true);
    const p = doc.positionAt(base + hole);
    e.selection = new vscode.Selection(p, p);
    e.revealRange(new vscode.Range(p, p));
    caret = { doc, version: doc.version, offset: base + hole };
    if (stuck && r.text === stuck.out) { await vscode.commands.executeCommand("editor.action.triggerSuggest"); return `${stuck.out} has no "${stuck.rest}": say one of these`; }
    return text.trim().split("\n")[0].slice(0, 80);
  },

  async open({ path: p, line }) {
    if (!p) throw new Error("open needs a path");
    let uri;
    try {
      const full = inside(p);
      if (fs.statSync(full).isFile()) uri = vscode.Uri.file(full);
    } catch { /* a spoken name rather than a path: look for it */ }
    let others = [];
    if (!uri) {
      const hits = await find(p);
      if (!hits.length) throw new Error(`no file like "${p}"`);
      uri = hits[0][1];
      others = hits.slice(1, 6).filter(([s]) => s === hits[0][0]).map(([, u]) => rel(u));
    }
    await show(uri, line);
    return `opened ${rel(uri)}` + (others.length ? `; also matching: ${others.join(", ")}` : "");
  },

  async goto({ line, query }) {
    const e = editor();
    if (line) { jump(e, line); return `at line ${line}`; }
    if (!query) throw new Error("goto needs a line or a query");
    const flat = (list) => (list || []).flatMap((s) => [s, ...flat(s.children)]);
    const all = flat(await vscode.commands.executeCommand("vscode.executeDocumentSymbolProvider", e.document.uri));
    const q = plain(query), name = (s) => plain(s.name.replace(/\(.*/, ""));
    const s = all.find((s) => name(s) === q) || all.find((s) => name(s).includes(q));
    let at = s && (s.selectionRange || s.location.range).start;
    if (!at) {
      const doc = e.document;
      for (let i = 0; i < doc.lineCount && !at; i++) if (plain(doc.lineAt(i).text).includes(q)) at = new vscode.Position(i, 0);
    }
    if (!at) throw new Error(`"${query}" is not in this file`);
    jump(e, at.line + 1);
    return `at line ${at.line + 1}`;
  },

  async find({ query }) {
    const hits = (await find(query || "")).slice(0, 15).map(([, u]) => rel(u));
    return hits.length ? hits.join("\n") : `no file like "${query}"`;
  },

  async search({ query }) {
    if (!query) throw new Error("search needs a query");
    if (!folders().length) throw new Error("no folder is open in VS Code");
    vscode.commands.executeCommand("workbench.action.findInFiles", { query, triggerSearch: true, isRegex: false });
    const out = (await ripgrep(query, folders()[0].uri.fsPath)).trim().split("\n").filter(Boolean).map((l) => l.replace(/^\.\//, ""))
      .filter((l) => !secretFile(l.split(":")[0]));
    return out.length ? out.slice(0, 25).join("\n") + (out.length > 25 ? `\n(${out.length - 25} more)` : "") : `"${query}" was not found`;
  },

  async create({ path: p, text }) {
    if (!p) throw new Error("create needs a path");
    const full = inside(p);
    if (fs.existsSync(full)) throw new Error(`${p} already exists`);
    const uri = vscode.Uri.file(full), edit = new vscode.WorkspaceEdit();
    edit.createFile(uri, { overwrite: false, contents: Buffer.from(text || "") });
    if (!(await vscode.workspace.applyEdit(edit))) throw new Error(`could not create ${p}`);
    const e = await show(uri);
    jump(e, e.document.lineCount);
    return `created ${rel(uri)}`;
  },

  async edit({ from, to, text }) {
    const e = editor(), doc = e.document;
    if (seen.get(doc) !== doc.version) throw new Error("the file changed since you last saw it; look at the lines below and try again");
    if (!(from >= 1)) throw new Error("edit needs from, a line number");
    if (to === undefined) to = from - 1;
    if (from > doc.lineCount + 1 || to > doc.lineCount || to < from - 1) throw new Error(`lines ${from}-${to} are not in this file of ${doc.lineCount} lines`);
    let body = (text ?? "").replace(/\r?\n$/, "");
    const drop = text === undefined || text === "";
    let range, insert;
    if (to < from) { // insert before line "from"
      if (from > doc.lineCount) { range = new vscode.Range(doc.lineCount - 1, 1e6, doc.lineCount - 1, 1e6); insert = "\n" + body; }
      else { range = new vscode.Range(from - 1, 0, from - 1, 0); insert = body + "\n"; }
    } else if (drop && to < doc.lineCount) { range = new vscode.Range(from - 1, 0, to, 0); insert = ""; }
    else if (drop && from > 1) { range = new vscode.Range(from - 2, 1e6, to - 1, 1e6); insert = ""; }
    else { range = new vscode.Range(from - 1, 0, to - 1, 1e6); insert = body; }
    const edit = new vscode.WorkspaceEdit();
    edit.replace(doc.uri, doc.validateRange(range), insert);
    if (!(await vscode.workspace.applyEdit(edit))) throw new Error("VS Code refused the edit");
    seen.set(doc, doc.version);
    const last = drop ? Math.min(from, doc.lineCount) : from + body.split("\n").length - 1;
    jump(vscode.window.activeTextEditor || e, last, doc.lineAt(Math.min(last, doc.lineCount) - 1).text.length);
    return drop ? `deleted lines ${from}-${to}` : `lines ${from}-${last} written`;
  },

  async select({ from, to, then }) {
    const e = editor(), d = e.document;
    const a = Math.max(1, from), b = Math.min(to || from, d.lineCount);
    e.selection = new vscode.Selection(a - 1, 0, b - 1, d.lineAt(b - 1).text.length);
    e.revealRange(e.selection);
    if (then === "copy" || then === "comment") await vscode.commands.executeCommand(commands[then]);
    return `selected lines ${a}-${b}`;
  },

  async rename({ query, text }) {
    const e = editor(), doc = e.document;
    if (!query || !/^[\p{L}_$][\p{L}\p{N}_$]*$/u.test(text || "")) throw new Error("rename needs query, the current name, and text, a valid new name");
    const word = new RegExp(`(?<![\\w$])${query.replace(/[^\w]/g, "\\$&")}(?![\\w$])`, "g");
    const cur = doc.offsetAt(e.selection.active);
    const at = [...doc.getText().matchAll(word)].map((m) => m.index).sort((a, b) => Math.abs(a - cur) - Math.abs(b - cur))[0];
    if (at === undefined) throw new Error(`"${query}" is not in this file`);
    const edit = await vscode.commands.executeCommand("vscode.executeDocumentRenameProvider", doc.uri, doc.positionAt(at), text);
    if (!edit || !edit.size) throw new Error("this language has no rename support here; edit the lines instead");
    if (!(await vscode.workspace.applyEdit(edit))) throw new Error("VS Code refused the rename");
    return `renamed ${query} to ${text} in ${edit.size} file(s)`;
  },

  // insert types at the cursor, over any selection, exactly as given.
  async insert({ text }) {
    const e = editor();
    if (!(await e.edit((b) => e.selections.forEach((s) => b.replace(s, text || ""))))) throw new Error("VS Code refused the edit");
    e.selections = e.selections.map((s) => new vscode.Selection(s.end, s.end));
    e.revealRange(e.selection);
    return "inserted";
  },

  // terminal runs a shell command the user asked for and returns what it printed. One
  // that could destroy something is only typed in: it waits for "run it".
  async terminal({ text, own }) {
    const term = await terminalBeside(own || []);
    term.show(true);
    if (!text) return "terminal shown";
    if (/[\r\n]/.test(text)) throw new Error("one command at a time");
    if (pending) { pending.sendText("\x15", false); pending = null; } // wipe a held command, or this one joins it
    if (risky.test(text)) {
      pending = term;
      held = Date.now();
      term.sendText(text, false);
      return "typed in but NOT run, because it can destroy or publish something. Ask the user; saying \"run it\" runs it";
    }
    for (let i = 0; !term.shellIntegration && i < 40; i++) await new Promise((r) => setTimeout(r, 50));
    if (!term.shellIntegration) { term.sendText(text); return "running; its output is in the terminal"; }
    const run = term.shellIntegration.executeCommand(text);
    let out = "", code;
    const ended = new Promise((ok) => {
      const s = vscode.window.onDidEndTerminalShellExecution((e) => { if (e.execution === run) { code = e.exitCode; s.dispose(); ok(); } });
      setTimeout(() => { s.dispose(); ok(); }, 6000);
    });
    (async () => { for await (const d of run.read()) out = (out + d).slice(-20000); })();
    await ended;
    await new Promise((r) => setTimeout(r, 30));
    out = out.replace(/\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b\[[0-9;?]*[ -\/]*[@-~]|\x1b[@-_]|\r/g, "").trim();
    return `${code === undefined ? "still running" : `exit code ${code}`}\n${out.length > 3000 ? "…" + out.slice(-3000) : out}`;
  },

  async confirm() {
    if (!pending || Date.now() - held > 5 * 60_000) throw new Error("nothing is waiting to be run"); // later, "run it" means something else
    pending.sendText("", true);
    pending = null;
    return "running";
  },

  async command({ name, count }) {
    const id = commands[name];
    const doc = vscode.window.activeTextEditor?.document;
    if (name === "save" && doc && !doc.isUntitled) { // unlike the command, this waits for the disk
      if (!(await doc.save())) throw new Error("the file could not be saved");
      return "saved";
    }
    if (!id) throw new Error(`unknown command "${name}"; have ${Object.keys(commands).join(", ")}`);
    for (let i = Math.min(Math.max(1, count || 1), 100); i > 0; i--) await vscode.commands.executeCommand(id);
    return "done";
  },
};

let spare = null; // the terminal opened because swoop runs in the user's

// terminalBeside is the active terminal, unless swoop itself runs in it: whatever is typed
// there, swoop takes for a request. own are its process and those it was started from.
async function terminalBeside(own) {
  const active = vscode.window.activeTerminal;
  if (active && !own.includes(await active.processId)) return active;
  if (!spare || !vscode.window.terminals.includes(spare)) spare = vscode.window.createTerminal({ cwd: folders()[0]?.uri });
  return spare;
}

async function answer(line) {
  let error, text = "";
  try {
    const q = JSON.parse(line);
    if (q.op === "preview") { ops.preview(q).catch(() => {}); return { text }; } // cheap, and never waited for
    clearGhost();
    if (!Object.hasOwn(ops, q.op)) throw new Error(`unknown op "${q.op}"`);
    text = await ops[q.op](q);
  } catch (e) { error = String((e && e.message) || e); }
  return { text, error, context: context() };
}

function serve(sock) {
  let buf = "";
  sock.setEncoding("utf8");
  sock.on("error", () => {});
  let turn = Promise.resolve();
  sock.on("data", (d) => {
    buf += d;
    for (let i; (i = buf.indexOf("\n")) >= 0; ) {
      const line = buf.slice(0, i);
      buf = buf.slice(i + 1);
      turn = turn.then(() => answer(line)).then((r) => sock.write(JSON.stringify(r) + "\n"));
    }
  });
}

exports.activate = (ctx) => {
  const windows = process.platform === "win32";
  const base = windows ? process.env.LOCALAPPDATA && path.join(process.env.LOCALAPPDATA, "swoop", "run") : process.env.XDG_RUNTIME_DIR;
  if (!base) return;
  const dir = path.join(base, "swoop-code"); // the runtime directory is private to this user
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  const file = path.join(dir, `${process.pid}.sock`);
  fs.rmSync(file, { force: true });
  if (vscode.window.state.focused) lastFocus = Date.now();
  // Windows has pipes instead of socket files; the file then says which one.
  const at = windows ? `\\\\.\\pipe\\swoop-code-${crypto.randomUUID()}` : file;
  const server = net.createServer(serve).listen(at, () => windows ? fs.writeFileSync(file, at) : fs.chmodSync(file, 0o600));
  server.on("error", (e) => console.error("swoop bridge:", e));
  ctx.subscriptions.push(
    vscode.window.onDidChangeWindowState((s) => { if (s.focused) lastFocus = Date.now(); }),
    vscode.workspace.onDidCloseTextDocument((d) => seen.delete(d)),
    { dispose() { server.close(); fs.rmSync(file, { force: true }); } });
};
