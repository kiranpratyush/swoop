// Turns spoken code into code without a model: "fmt dot print line hello world" becomes
// fmt.Println("hello world"). Nothing here knows about VS Code. Names come from the
// caller: those in the file, and whatever the language server offers after a prefix.
//
// The result says whether it is sure. Being wrong costs the user more than being slow, so
// everything that is not plainly code is left to the model.

const words = (s) => new Set(s.split(/\s+/));

const cLike = { comment: "//", semi: true, block: (h) => `${h} {\n\t$0\n}`, cond: (c) => `(${c})`, and: "&&", or: "||", not: "!", nil: "null", yes: "true", no: "false", self: "this", name: "camel" };
const js = {
  ...cLike, keywords: words("const let var function return if else for while of in new class extends import from export default async await try catch finally throw typeof instanceof switch case break continue null undefined true false this super static"),
  types: words("string number boolean any void unknown never"), known: "console document window JSON Math Object Array Promise Map Set Date process require module exports parseInt parseFloat setTimeout Error String Number",
  print: "console.log", func: (n, a, r) => `function ${n}(${a})${r ? ": " + r : ""} {\n\t$0\n}`, range: (i, a, b) => `for (let ${i} = ${a}; ${i} < ${b}; ${i}++) {\n\t$0\n}`,
  each: (x, xs) => `for (const ${x} of ${xs}) {\n\t$0\n}`, declare: (n, v) => `const ${n} = ${v}`, kind: { class: (n) => `class ${n} {\n\t$0\n}`, interface: (n) => `interface ${n} {\n\t$0\n}` },
};
const langs = {
  go: {
    ...cLike, semi: false, cond: (c) => c, nil: "nil",
    keywords: words("var const func return if else for range type struct interface map chan go defer switch case default break continue fallthrough select package import nil true false"),
    types: words("string int int8 int16 int32 int64 uint uint8 uint32 uint64 float32 float64 bool byte rune error any"),
    known: "fmt os io err ctx len cap append make new panic recover delete copy close min max strings strconv errors time context sync bytes bufio json http filepath sort slices maps math log exec regexp",
    print: "fmt.Println", func: (n, a, r) => `func ${n}(${a})${r ? " " + r : ""} {\n\t$0\n}`, main: "func main() {\n\t$0\n}", range: (i, a, b) => `for ${i} := ${a}; ${i} < ${b}; ${i}++ {\n\t$0\n}`,
    each: (x, xs) => `for _, ${x} := range ${xs} {\n\t$0\n}`, declare: (n, v) => `${n} := ${v}`,
    kind: { struct: (n) => `type ${n} struct {\n\t$0\n}`, interface: (n) => `type ${n} interface {\n\t$0\n}` }, whileWord: "for", typeAfter: true,
  },
  python: {
    ...cLike, comment: "#", semi: false, block: (h) => `${h}:\n\t$0`, cond: (c) => c, and: "and", or: "or", not: "not ", nil: "None", yes: "True", no: "False", self: "self", name: "snake", elif: "elif",
    keywords: words("def return if elif else for while in class import from as with try except finally raise lambda yield pass break continue global assert async await None True False self not and or is del"),
    types: words("str int float bool list dict set tuple bytes"), known: "print len range open enumerate zip map filter sorted sum min max abs input super os sys re json math time random datetime Path np pd",
    print: "print", func: (n, a, r) => `def ${n}(${a})${r ? " -> " + r : ""}:\n\t$0`, main: "if __name__ == \"__main__\":\n\t$0", range: (i, a, b) => `for ${i} in range(${a === "0" ? "" : a + ", "}${b}):\n\t$0`,
    each: (x, xs) => `for ${x} in ${xs}:\n\t$0`, declare: (n, v) => `${n} = ${v}`, kind: { class: (n) => `class ${n}:\n\t$0` },
  },
  java: {
    ...cLike,
    keywords: words("public private protected static final void return if else for while new class interface extends implements import package try catch finally throw throws switch case default break continue null true false this super abstract synchronized enum var"),
    types: words("String int long double float boolean char byte short Integer Long Double Boolean List Map Set ArrayList HashMap Object"), known: "System Math Arrays Collections Collectors Optional Objects Exception RuntimeException",
    print: "System.out.println", func: (n, a, r) => `public ${r || "void"} ${n}(${a}) {\n\t$0\n}`, main: "public static void main(String[] args) {\n\t$0\n}", range: (i, a, b) => `for (int ${i} = ${a}; ${i} < ${b}; ${i}++) {\n\t$0\n}`,
    each: (x, xs) => `for (var ${x} : ${xs}) {\n\t$0\n}`, declare: (n, v) => `var ${n} = ${v}`, typeBefore: true,
    kind: { class: (n) => `public class ${n} {\n\t$0\n}`, interface: (n) => `public interface ${n} {\n\t$0\n}`, enum: (n) => `public enum ${n} {\n\t$0\n}` },
  },
  javascript: js, javascriptreact: js, typescript: { ...js, typeAfter: true, colon: true }, typescriptreact: { ...js, typeAfter: true, colon: true },
};

// What people say for a symbol. Longer phrases win.
const symbols = {
  dot: ".", period: ".", comma: ",", colon: ":", semicolon: ";", "semi colon": ";", equals: "=", equal: "=", "colon equals": ":=", "colon equal": ":=", "equals equals": "==", "equal equal": "==", "double equals": "==", "double equal": "==",
  "is equal to": "==", "equal to": "==", "triple equals": "===", "not equals": "!=", "not equal": "!=", "not equal to": "!=", "is not equal to": "!=", "bang equals": "!=",
  "less than": "<", "is less than": "<", "greater than": ">", "is greater than": ">", "less than or equal to": "<=", "greater than or equal to": ">=", "less than equal to": "<=", "greater than equal to": ">=", "less or equal": "<=", "greater or equal": ">=",
  plus: "+", minus: "-", times: "*", "multiplied by": "*", "divided by": "/", slash: "/", modulo: "%", mod: "%", "plus plus": "++", "minus minus": "--", "plus equals": "+=", "minus equals": "-=", "plus equal": "+=", "minus equal": "-=",
  "open paren": "(", "open parenthesis": "(", "open parentheses": "(", "left paren": "(", "open bracket": "[", "open square bracket": "[", "square bracket": "[", "open brace": "{", "open curly": "{", "open curly brace": "{", "open curly bracket": "{",
  "close paren": ")", "close parenthesis": ")", "close parentheses": ")", "right paren": ")", "close bracket": "]", "close square bracket": "]", "close brace": "}", "close curly": "}", "close curly brace": "}", "close curly bracket": "}",
  paren: "(", parens: "()", "empty parens": "()", ampersand: "&", star: "*", asterisk: "*", "fat arrow": "=>", "thin arrow": "->", "left arrow": "<-", "and and": "&&", "or or": "||", "logical and": "&&", "logical or": "||", underscore: "_", bang: "!", "question mark": "?", pipe: "|", "at sign": "@",
};
const longest = Math.max(...Object.keys(symbols).map((k) => k.split(" ").length));
const openers = { "(": ")", "[": "]", "{": "}" };

const units = "zero one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen".split(" ");
const tens = { twenty: 20, thirty: 30, forty: 40, fifty: 50, sixty: 60, seventy: 70, eighty: 80, ninety: 90 };

// number reads a spoken number at ws[i] and says how many words it took.
function number(ws, i) {
  if (/^\d+$/.test(ws[i])) return [ws[i + 1] === "point" && /^\d+$/.test(ws[i + 2] || "") ? `${ws[i]}.${ws[i + 2]}` : ws[i], ws[i + 1] === "point" && /^\d+$/.test(ws[i + 2] || "") ? 3 : 1];
  let total = 0, cur = 0, n = 0, last = "";
  for (; i + n < ws.length; n++) {
    const w = ws[i + n], u = units.indexOf(w);
    if (u >= 0 && (n === 0 || (last === "ten" && u > 0 && u < 10) || last === "hundred")) { cur += u; last = "unit"; }
    else if (tens[w] && (n === 0 || last === "hundred")) { cur += tens[w]; last = "ten"; }
    else if (w === "hundred" && n && cur < 100) { cur *= 100; last = "hundred"; }
    else if (w === "thousand" && n) { total = cur * 1000; cur = 0; last = "hundred"; }
    else break;
  }
  return n ? [String(total + cur), n] : null;
}

const plain = (s) => s.toLowerCase().replace(/[^\p{L}\p{N}]/gu, "");
const humps = (s) => s.match(/[A-Z]+(?![a-z])|[A-Z]?[a-z]+|\d+/g) || [];

// How the pieces of names are pronounced, or misheard.
const spoken = {
  println: ["println", "printline", "printlen", "printlin", "printlane", "printland", "printlnn"], printf: ["printf", "printeff", "printif"], sprintf: ["sprintf", "sprintif", "sprinteff", "sprint"], sprintln: ["sprintline"], errorf: ["errorf", "erroreff", "errorif"], fatalf: ["fatalf", "fataleff"],
  fmt: ["fmt", "format", "fumt", "fnt", "ftm", "fmd", "fmp", "femt", "effemt"], err: ["error", "er", "air"], ctx: ["context"], req: ["request"], res: ["response", "result"], resp: ["response"], msg: ["message"], cfg: ["config"], conf: ["config"], args: ["arguments", "arcs", "argument"],
  idx: ["index"], num: ["number"], str: ["string"], int: ["integer"], len: ["length", "lend", "lynn"], ln: ["line"], buf: ["buffer", "buff"], cmd: ["command"], tmp: ["temp"], dir: ["directory"], env: ["environment"], func: ["function", "funk"], chan: ["channel"], ptr: ["pointer"],
  src: ["source"], dst: ["destination"], btn: ["button"], el: ["element"], val: ["value"], var: ["variable"], os: ["oas"], json: ["jason", "jayson"], sys: ["sis"], db: ["database"], id: ["eyedee"], max: ["maximum"], min: ["minimum"], strconv: ["stringconv", "stirconv"], http: ["httpp"], bool: ["boolean"], ok: ["okay"],
  self: ["cell"], none: ["nun"], println_: [],
};

function forms(name) { // every way the whole name may have been written down
  let out = [""];
  for (const h of humps(name)) {
    const p = h.toLowerCase(), alts = [p, ...(spoken[p] || [])];
    out = out.flatMap((o) => alts.map((a) => o + a)).slice(0, 24);
  }
  const whole = plain(name);
  return [whole, ...(spoken[whole] || []), ...out];
}

function distance(a, b) {
  let row = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 1; i <= a.length; i++) {
    const next = [i];
    for (let j = 1; j <= b.length; j++) next[j] = Math.min(row[j] + 1, next[j - 1] + 1, row[j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1));
    row = next;
  }
  return row[b.length];
}

// match finds the candidate that was most likely said, or nothing. close allows a
// mishearing, which is safe only among the few names that can follow a dot.
function match(said, candidates, close) {
  const key = plain(said);
  if (!key) return null;
  let alias = null, near = null, second = 1e9, best = 1e9;
  for (const c of candidates) {
    if (plain(c.name) === key) return c;
    if (alias) continue;
    const f = forms(c.name);
    if (f.includes(key)) { alias = c; continue; }
    if (!close || key.length < 4) continue;
    const d = Math.min(...f.map((x) => Math.abs(x.length - key.length) > 3 ? 99 : distance(key, x) / Math.max(key.length, x.length)));
    if (d < best) { second = best; best = d; near = c; } else if (d < second) second = d;
  }
  return alias || (best <= 0.25 && second - best >= 0.08 ? near : null);
}

const cap = (w) => w.charAt(0).toUpperCase() + w.slice(1);
const styles = {
  camel: (ws) => ws.map((w, i) => (i ? cap(w) : w)).join(""), pascal: (ws) => ws.map(cap).join(""), snake: (ws) => ws.join("_"),
  constant: (ws) => ws.join("_").toUpperCase(), kebab: (ws) => ws.join("-"),
};
const nameable = (ws) => ws.length > 0 && ws.length <= 5 && /^[\p{L}_]/u.test(ws[0]);
// Words that begin a description of code rather than the code itself.
const prose = /^(that|which|to|for|this|it|its|the|a|an|my|our|all|every|each|some|with|out|what|whatever|everything|something|here|there|these|those|and|from|on|if|when|so|you|me)$/;

function tokens(said) {
  // "fmt" said letter by letter, or heard as words.
  const s = said.replace(/\b(?:f,? and t|f,? m,? t|f empty|eff em tee)(?=[\s.]+(?:dot|\w+\())/gi, "fmt").replace(/\(\)/g, " parens ").replace(/([\p{L}\p{N}_)])\.(?=[\p{L}_])/gu, "$1 dot ").replace(/(\d)\.(\d)/g, "$1 point $2").replace(/:=/g, " colon equals ").replace(/==/g, " double equals ").replace(/=/g, " equals ")
    .replace(/["“”`]/g, " ").replace(/[^\p{L}\p{N}_' ]+/gu, " ").replace(/(^|\s)'|'(?=\s|$)/g, " ");
  return s.trim().split(/\s+/).filter(Boolean).filter((w) => !/^(uh|um|hmm|uhm|er)$/i.test(w));
}

class Writer {
  constructor(lang, ctx, sure) {
    this.l = langs[lang]; this.ctx = ctx; this.force = ctx.force; this.sure = sure; this.out = ""; this.asked = new Map();
    const names = ctx.names.map((name) => ({ name }));
    this.local = [...names, ...this.l.known.split(" ").map((name) => ({ name })), ...[...this.l.types].map((name) => ({ name, type: true }))];
  }

  doubt(why) { if (!this.why) this.why = why; this.sure = false; }

  async offered(prefix) {
    if (!this.asked.has(prefix)) this.asked.set(prefix, await this.ctx.complete(prefix));
    return this.asked.get(prefix);
  }

  coin(ws, style) { return (styles[style || this.l.name])(ws.flatMap((w) => (/_/.test(w) ? w.split("_").filter(Boolean) : [w.toLowerCase()]))); }

  // lookup resolves the longest start of ws that is a name; it returns [candidate, words used].
  async lookup(ws, member, base) {
    const pool = member ? await this.offered(base) : this.local;
    for (let n = Math.min(ws.length, 6); n > 0; n--) {
      const hit = match(ws.slice(0, n).join(""), pool, member);
      if (hit) return [hit, n];
    }
    if (!member && ws[0].length > 1) { // perhaps a package or something from another file
      const offers = await this.offered(base + ws[0].toLowerCase());
      for (let n = Math.min(ws.length, 5); n > 0; n--) {
        const hit = match(ws.slice(0, n).join(""), offers, false);
        if (hit) return [hit, n];
      }
    }
    return null;
  }

  keyword(w) {
    const l = this.l, k = { nil: l.nil, null: l.nil, none: l.nil, true: l.yes, false: l.no, this: l.self, self: l.self }[w];
    if (k) return k;
    if (l.keywords.has(w)) return w;
    for (const t of l.types) if (t.toLowerCase() === w || (w === "integer" && t === "int") || (w === "boolean" && t === "bool")) return t;
    return "";
  }

  // code writes an expression or a simple statement. declaring: the first name is new.
  async code(ws, { declaring = false, prefix = "", inCall = false } = {}) {
    let out = "", stack = [], type = false, value = !inCall && !!this.ctx.carry;
    this.ctx.carry = false;
    // value: the last thing written was an operand
    const low = ws.map((w) => w.toLowerCase());
    const put = (s) => { out += s; };
    const gap = () => { if (value || (out && /[\w)\]}"]$/.test(out))) put(" "); };
    for (let i = 0; i < ws.length;) {
      let sym = "", n = Math.min(longest, ws.length - i);
      for (; n > 0; n--) if ((sym = symbols[low.slice(i, i + n).join(" ")])) break;
      const w = low[i];
      if (sym) {
        i += n;
        if (sym === "_") { put(" _"); value = true; continue; }
        if (openers[sym]) { if (sym === "{" && value) put(" "); put(sym); stack.push(openers[sym]); value = false; continue; }
        if (sym === "()") { put("()"); value = true; continue; }
        if (")]}".includes(sym)) { if (stack[stack.length - 1] === sym) stack.pop(); else if (stack.length || inCall) this.doubt("brackets do not match"); put(sym); value = true; continue; }
        if (sym === ".") { put("."); value = false; if (i === ws.length) break; const at = await this.member(ws, i, prefix + out); if (!at) return out; put(at.text); i = at.next; value = true; if (at.call) return out + this.close(stack); continue; }
        if (sym === "," || sym === ";") put(sym + " ");
        else if (sym === ":") put(this.l.block("x").includes(":") && i === ws.length ? ":" : ": ");
        else if (sym === "++" || sym === "--" || sym === "?") put(sym);
        else if (sym === "!" || sym === "@" || ((sym === "&" || sym === "*" || sym === "-" || sym === "<-") && !value)) put(sym);
        else put(`${/\s$/.test(out) || !out ? "" : " "}${sym} `);
        value = false; type = false;
        continue;
      }
      if (/^(quote|quotes)$/.test(w) || (w === "string" && i + 1 < ws.length && /(^|[(,=+]\s*|return )$/.test(out) && (out || inCall))) {
        let j = i + 1;
        while (j < ws.length && !/^(unquote|quote|quotes)$/.test(low[j]) && !(/^(end|close|and)$/.test(low[j]) && /^(quote|quotes|string)$/.test(low[j + 1] || "")) && !(low[j] === "close" && /^paren/.test(low[j + 1] || ""))) j++;
        if (value) put(" ");
        put(JSON.stringify(ws.slice(i + 1, j).join(" "))); value = true;
        i = low[j] === "close" && /^paren/.test(low[j + 1] || "") ? j : j + (/^(end|close|and)$/.test(low[j] || "") ? 2 : 1);
        continue;
      }
      if (/^(and|or|not)$/.test(w) && out + w) {
        const op = { and: this.l.and, or: this.l.or, not: this.l.not }[w];
        if (w === "not" ? !value : value) { put(w === "not" ? op : ` ${op} `); value = false; i++; continue; }
      }
      if (w === "is" && value) { // "x is nil", "x is not nil", "x is five"
        const neg = low[i + 1] === "not";
        put(this.l === langs.python && /^(none|nil|null)$/.test(low[i + (neg ? 2 : 1)] || "") ? (neg ? " is not " : " is ") : neg ? " != " : " == ");
        value = false; i += neg ? 2 : 1; continue;
      }
      if (w === "of" && value && !this.l.keywords.has("of")) { put("("); stack.push(")"); value = false; i++; continue; }
      const num = number(low, i);
      if (num) { gap(); put(num[0]); value = true; i += num[1]; continue; }
      if (styles[w] && i + 1 < ws.length) {
        let j = i + 1; while (j < ws.length && !symbols[low[j]] && !symbols[low.slice(j, j + 2).join(" ")]) j++;
        gap(); put(this.coin(ws.slice(i + 1, j), w)); value = true; i = j; continue;
      }
      const kw = this.keyword(w);
      if (kw) { gap(); put(kw); value = true; type = this.l.types.has(kw); if (/^(var|let|const|def|func|class)$/.test(kw)) declaring = true; if (/^(return|new|await|throw|in|of|go|defer|raise|not)$/.test(kw)) { put(" "); value = false; } i++; continue; }
      // A run of ordinary words: one or more names.
      let j = i + 1;
      while (j < ws.length && !this.keyword(low[j]) && !number(low, j) && !/^(quote|of|is|and|or|not)$/.test(low[j]) && ![1, 2, 3].some((k) => symbols[low.slice(j, j + k).join(" ")])) j++;
      const run = ws.slice(i, j);
      if (declaring || (this.l.typeBefore && type)) {
        if (!nameable(run) || prose.test(run[0].toLowerCase())) this.doubt("not a name");
        gap(); put(this.coin(run)); value = true; declaring = type = false; i = j; continue;
      }
      const hit = await this.lookup(run, false, prefix + out);
      if (!hit) {
        if (inCall && !out) { put(JSON.stringify(run.join(" "))); value = true; i = j; continue; }
        if (/^\s*(=|:=)/.test(" " + (symbols[low.slice(j, j + 2).join(" ")] || symbols[low[j]] || "")) && !/==/.test(symbols[low.slice(j, j + 2).join(" ")] || "") && !out && symbols[low.slice(j, j + 2).join(" ")] === ":=") {
          put(this.coin(run)); value = true; i = j; continue;
        }
        this.doubt(`no name like "${run.join(" ")}"`);
        gap(); put(this.coin(run)); value = true; i = j; continue;
      }
      if (inCall && !out && hit[1] < run.length) { put(JSON.stringify(run.join(" "))); value = true; i = j; continue; }
      if (value && !type) this.doubt("two names side by side");
      gap(); put(hit[0].name); value = true; type = !!hit[0].type; i += hit[1];
      if (!hit[0].type && hit[0].call && i < j) { const a = await this.call(ws, i, prefix + out); return out + a + this.close(stack); }
    }
    return out + this.close(stack);
  }

  close(stack) { return stack.length ? (this.hole ? "" : ((this.hole = true), "$0")) + stack.reverse().join("") : ""; }

  // member writes what follows a dot. A function takes the rest as its argument.
  async member(ws, i, base) {
    const low = ws.map((w) => w.toLowerCase());
    let j = i;
    while (j < ws.length && !number(low, j) && !/^(quote|of|string|with)$/.test(low[j]) && ![1, 2, 3].some((k) => symbols[low.slice(j, j + k).join(" ")])) j++;
    const run = ws.slice(i, Math.max(j, i + 1));
    const hit = await this.lookup(run, true, base);
    if (!hit) {
      const some = (await this.offered(base)).length;
      if (some || !this.force) { if (this.sure && some) this.stuck = { rest: ws.slice(i).join(" "), out: base }; this.doubt(`nothing like "${run.join(" ")}" here`); }
      if (!this.force) return null;
      return { text: this.coin(run), next: i + run.length };
    }
    const [m, n] = hit;
    i += n;
    const next = [1, 2, 3].map((k) => symbols[low.slice(i, i + k).join(" ")]).filter(Boolean)[0];
    if (!m.call) { if (i < j) this.doubt("words left over"); return { text: m.name, next: i }; }
    if (next) return { text: m.name + (/^[.,)\]=+\-*/<>&|:]/.test(next) && !next.startsWith("(") && next !== "=" ? "()" : ""), next: i };
    return { text: m.name + (await this.call(ws, i, base + m.name)), next: ws.length, call: true };
  }

  async call(ws, i, base) {
    if (/^(of|with)$/i.test(ws[i] || "")) i++;
    if (i >= ws.length) { const s = this.hole ? "()" : "($0)"; this.hole = true; return s; }
    const parts = [];
    let cur = [], quoted = false;
    for (const w of ws.slice(i)) { if (/^(quote|string)$/i.test(w)) quoted = true; if (/^comma$/i.test(w)) { parts.push(cur); cur = []; } else cur.push(w); }
    parts.push(cur);
    const out = [];
    for (const p of parts) {
      if (p.length > 1 && /^(close)$/i.test(p[p.length - 2]) && /^paren/i.test(p[p.length - 1])) p.splice(-2);
      out.push(p.length ? await this.code(p, { inCall: true, prefix: base + "(" + out.map((o) => o + ", ").join("") }) : "");
    }
    return `(${out.join(", ").replace("$0", "")}$0)`.replace(/\$0\)$/, () => (this.hole ? ")" : ")"));
  }

  async params(ws) {
    if (!ws.length || /^(no|nothing)$/.test(ws[0])) return "";
    const parts = [[]];
    if (ws.length > 1 && /^(parameters?|params?|arguments?|args)$/.test(ws[0])) ws = ws.slice(1);
    for (const w of ws) if (/^(and|comma)$/.test(w)) parts.push([]); else parts.at(-1).push(w);
    const out = [];
    for (const p of parts.filter((p) => p.length)) {
      const ty = (w) => { const k = this.keyword(w); return this.l.types.has(k) ? k : (this.local.find((c) => c.name.toLowerCase() === w && /^[A-Z]/.test(c.name)) || {}).name; };
      if (p.length > 2 && /^an?$/.test(p[0])) p.shift();
      const last = p.length > 1 && ty(p.at(-1)), first = p.length > 1 && ty(p[0]);
      const t = last || first, n = p.slice(last ? 0 : first ? 1 : 0, last ? -1 : undefined).filter((w) => !/^(of|type|as)$/.test(w));
      if (!nameable(n) || n.some((w) => w !== "a" && prose.test(w)) || (!t && (this.l.typeBefore || (this.l.typeAfter && !this.l.colon)))) this.doubt("a parameter is not clear");
      const id = this.coin(n);
      out.push(!t ? id : this.l.typeBefore ? `${t} ${id}` : this.l.typeAfter ? `${id}${this.l.colon ? ":" : ""} ${t}` : this.l === langs.python ? `${id}: ${t}` : id);
    }
    return out.join(", ");
  }

  // statement tries the shapes that have a template; otherwise it is plain code.
  async statement(ws) {
    const l = this.l, low = ws.map((w) => w.toLowerCase()), s = low.join(" ");
    const from = (n) => ws.slice(n);
    let m;
    if (l.main && /^(public )?static (void|with|wide|white|word|boyd) (main|men|mean|maine|mane)\b|^(public )?static .*\b(main|men) ?string\b|^((a|the) )?main (function|method)$|^(func|function|def) main$|^public static .*\bmainstream\b/.test(s)) return l.main;
    if (l === langs.go && /^if (err|error|air|er|there is an error)( is)?( not| not equals| not equal to| bang equals)? ?(nil|null|nail|neil|nill|mill)$/.test(s) && /not|bang/.test(s)) return `if err != nil {\n\treturn ${this.ctx.returnsErr === false ? "" : "err"}$0\n}`;
    if ((m = /^(?:function|method|func|def|funk)(?: (?:called|named|name))? (.+?)(?: (?:with|that takes|which takes|taking|takes|accepting) (.+?))?(?: (?:returning|returns|that returns|and returns|and returning) (.+))?$/.exec(s))) {
      const n = m[1].split(" ");
      if (!nameable(n) || n.some((w) => prose.test(w) || symbols[w])) { this.doubt("a description, not a name"); return ""; }
      const p = await this.params((m[2] || "").split(" ").filter(Boolean));
      let r = "";
      if (m[3]) { r = await this.code(m[3].replace(/^an? /, "").split(" ")); }
      return l.func(this.coin(n), p, r);
    }
    if ((m = /^(class|struct|interface|enum)(?: (?:called|named|name))? (.+?)(?: extends (.+))?$/.exec(s)) && l.kind[m[1]]) {
      const n = m[2].split(" ");
      if (!nameable(n) || n.some((w) => prose.test(w))) { this.doubt("a description, not a name"); return ""; }
      const base = m[3] && this.coin(m[3].split(" "), "pascal"), text = l.kind[m[1]](this.coin(n, "pascal"));
      return !base ? text : l === langs.python ? text.replace(":", `(${base}):`) : text.replace(" {", ` extends ${base} {`);
    }
    if ((m = /^for (\w+)(?: (?:from|equals|is|in range(?: from)?) (.+?))? (?:to|until|up to|till) (.+)$/.exec(s)) && m[2]) {
      const i = this.name1(m[1]);
      this.local.unshift({ name: i });
      return l.range(i, await this.code(m[2].split(" ")), await this.code(m[3].split(" ")));
    }
    if ((m = /^for (?:each |every )?(.+?) (?:in|of) (?:range (?:of )?)?(.+)$/.exec(s))) {
      const n = m[1].split(" ").filter((w) => !/^(a|an|the)$/.test(w));
      if (!nameable(n) || n.length > 3) this.doubt("not a name");
      if (l === langs.python && / in range /.test(s)) return l.range(this.coin(n), "0", await this.code(m[2].split(" ")));
      return l.each(this.coin(n), await this.code(m[2].split(" ")));
    }
    if ((m = /^(if|else if|elif|while) (.+)$/.exec(s))) {
      const c = await this.code(from(m[1].split(" ").length));
      const k = m[1] === "while" ? l.whileWord || "while" : m[1] === "if" ? "if" : l.elif || "else if";
      if (c.includes("$0")) return `${k} ${l.cond(c)}`;
      return l.block(`${k} ${l.cond(c)}`);
    }
    if (/^else$/.test(s)) return l.block("else");
    if (/^try( (catch|except))?$/.test(s)) return l === langs.python ? "try:\n\t$0\nexcept Exception as e:\n\traise" : l === langs.go ? (this.doubt("Go has no try"), "") : `try {\n\t$0\n} catch (${l.typeBefore ? "Exception " : ""}e) {\n}`;
    if ((m = /^(comment|to ?do) (.+)$/.exec(s)) && !/^comment (out|line|lines|this|that|the|it|on)\b/.test(s)) return `${l.comment} ${m[1] === "comment" ? cap(from(1).join(" ")) : "TODO: " + from(low[0] === "to" ? 2 : 1).join(" ")}`;
    if (/^print\b/.test(s) && !/^print (line )?(dot|open|paren)/.test(s)) {
      let a = from(/^print (line|ln)\b/.test(s) ? 2 : 1);
      if (a[0] && /^(this|that|the|it|all|every|my|out)$/i.test(a[0])) { this.doubt("not clear what to print"); return ""; }
      const c = await this.call(a, 0, this.ctx.start + l.print);
      return l.print + c;
    }
    if ((m = /^set (.+?) to (.+)$/.exec(s))) {
      const left = await this.code(m[1].split(" "));
      return `${left} = ${await this.code(from(m[1].split(" ").length + 2))}`;
    }
    if ((m = /^(?:(?:new )?(?:variable|let|const|var|constant)(?: (?:called|named))?) (.+?) (?:equals|equal|equal to|be|is|to) (.+)$/.exec(s)) && (low[0] === "variable" || low[0] === "new" || !l.keywords.has(low[0]) || !/ (equals|equal) /.test(s))) {
      const n = m[1].split(" ");
      if (!nameable(n) || n.some((w) => prose.test(w))) this.doubt("not a name");
      return l.declare(this.coin(n), await this.code(m[2].split(" ")));
    }
    if ((m = /^import (.+)$/.exec(s)) && l === langs.go) { const [hit] = (await this.lookup(from(1), false, "")) || []; if (!hit) this.doubt("unknown package"); return `import "${hit ? hit.name : from(1).join("/")}"`; }
    if (low.length === 1 && /^(break|continue|pass|return)$/.test(s) && (l.keywords.has(s))) return s;
    if (/^(for|if|while|else|class|switch|try)$/.test(low[0])) this.doubt("an unfinished " + low[0]);
    return this.code(ws, { prefix: this.ctx.start });
  }

  name1(w) { return { eye: "i", hi: "i", jay: "j", kay: "k", ex: "x" }[w] || w; }
}

const code = Object.keys(symbols).filter((k) => !/^(period|star|slash|times|pipe|plus|minus|equal|square bracket|mod|bang)$/.test(k)).join("|");
const signal = new RegExp(`\\b(${code}|quote|underscore|camel|snake|pascal)\\b`);
const starts = /^(func|function|def|method|class|struct|interface|enum|for|if|else|elif|while|return|import|print|try|comment|to ?do|set|let|var|const|variable|new variable|constant|public|private|protected|static|main (function|method)|break|continue|pass|int|string|boolean|bool|double|float|async|await|defer|go func|throw|raise|package)\b/;
const lead = /^(?:okay|ok|and|now|then|so|please|just|only|let's|lets|let us|write|type|insert|add|create|make|define|declare|put|dictate|a|an|the|new|here|use|i want to|can you|could you)$/i;
const literal = /^(write|type|insert|dictate)$/i;

const request = /^(open|go|goto|close|show|find|search|explain|what|how|why|where|who|which|run|build|test|change|rename|delete|remove|move|fix|refactor|look|tell|read|check|play|switch|scroll|undo|redo|save|start|stop|help|give|do|does|is|are|copy|paste|select|replace)$/i;

// dictate returns {text, sure, why, stuck}. "$0" in text is where the cursor goes.
async function dictate(said, ctx) {
  if (!langs[ctx.lang]) return ctx.force ? { text: said, sure: true } : { text: "", sure: false, why: "not a language I know" };
  let ws = tokens(said), force = !!ctx.force;
  while (ws.length > 1 && lead.test(ws[0]) && !(/^new$/i.test(ws[0]) && !/^(function|class|method|struct|variable|interface|enum)$/i.test(ws[1]))) { if (literal.test(ws[0])) force = true; ws.shift(); }
  ws = ws.join(" ").replace(/ (inside (it|there|this|that)|in it|in there|over here|here|please)$/i, "").split(" ").filter(Boolean);
  const s = ws.join(" ").toLowerCase();
  const no = (why) => ({ text: "", sure: false, why });
  if (!s) return no("nothing said");
  if (!signal.test(s) && !starts.test(s) && !ctx.after && !force && !(ctx.carry && continues(s))) return no("not code");
  if (!force && request.test(ws[0]) && !(ctx.names.some((n) => n.toLowerCase() === ws[0].toLowerCase()) && symbols[(ws[1] || "").toLowerCase()]) && !/^go func\b/.test(s)) return no("a request");
  const w = new Writer(ctx.lang, { start: "", ...ctx, force }, true);
  // After "fmt." or "f(" the words continue what is there.
  let text;
  if (ctx.after === ".") { const at = await w.member(ws, 0, ctx.start || ""); text = at ? at.text : ""; if (at && at.next < ws.length) { const rest = await w.code(ws.slice(at.next), { prefix: (ctx.start || "") + text }); text += rest; } }
  else if (ctx.after === "(" && !signal.test(s)) {
    text = (await w.call(ws, 0, ctx.start || "")).slice(1, -1);
    if (text.includes('"') && !force && !/^string /.test(s)) return no("may not be meant as text");
  }
  else text = await w.statement(ws);
  if (text && w.l.semi && ctx.statement && ctx.semi !== false && !/[;{}.]$|\n|^\/\/|\bclass\b/.test(text) && !/^(\w+)$/.test(text)) text += ";";
  // Forced means the user said it is code, so new names are fine; an unmatched member is not.
  const sure = !!text && (w.sure || (force && !w.stuck));
  return { text, sure, why: w.why, stuck: w.stuck };
}

// continues reports words that carry on a line ("plus one", "dot name") rather than start one.
function continues(said) {
  const ws = tokens(said).map((w) => w.toLowerCase());
  return /^(and|or|is|as|in|of)$/.test(ws[0] || "") && !/^print$/.test(ws[1] || "") || [1, 2, 3, 4].some((n) => symbols[ws.slice(0, n).join(" ")]);
}

// ended reports whether a line could be over: its last word is not one that needs more.
function ended(lang, before, said) {
  const l = langs[lang], last = (/([\w"'`)\]};]+)\s*$/.exec(before) || [])[1], first = (tokens(said)[0] || "").toLowerCase();
  if (!l || !last || l.types.has(last) || (l.keywords.has(last) && !/^(break|continue|pass|nil|null|None|true|false|True|False|return)$/.test(last)) || last === "return") return false;
  return ![...l.types].some((t) => t.toLowerCase() === first);
}

module.exports = { dictate, ended, continues, langs, match, tokens };
