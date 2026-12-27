// Runs in an isolated world: it shares the page's DOM but not its scripts, so a page
// cannot interfere. Refs stay attached to their elements between snapshots.
globalThis.swoop ||= (() => {
  const ids = new WeakMap(), els = new Map();
  let next = 1;
  const ref = (el) => {
    let id = ids.get(el);
    if (!id) { ids.set(el, id = next++); els.set(id, new WeakRef(el)); }
    return id;
  };
  const get = (id) => {
    const el = els.get(id)?.deref();
    if (!el || !el.isConnected) throw new Error(`[${id}] is no longer on the page`);
    return el;
  };
  const squash = (s, n = 120) => { s = (s || "").replace(/\s+/g, " ").trim(); return s.length > n ? s.slice(0, n) + "…" : s; };
  const win = (el) => el.ownerDocument.defaultView;
  const roles = new Set("button link checkbox radio combobox textbox searchbox tab menuitem menuitemradio menuitemcheckbox option switch slider spinbutton treeitem".split(" "));
  const kind = (el) => {
    const t = el.localName;
    if (t === "input") return el.type === "hidden" ? "" : ["submit", "button", "reset", "image"].includes(el.type) ? "button" : ["checkbox", "radio"].includes(el.type) ? el.type : ["text", ""].includes(el.type) ? "textbox" : `${el.type} field`;
    if (t === "textarea") return "textbox";
    if (t === "select") return "select";
    if (t === "button" || t === "summary") return "button";
    const r = el.getAttribute("role");
    if (roles.has(r)) return r;
    if (el.isContentEditable && !el.parentElement?.isContentEditable) return "textbox";
    if (t === "a" && el.href) return "link";
    return "";
  };
  const isField = (el, k) => ["input", "textarea", "select"].includes(el.localName) && k !== "button" || ["textbox", "combobox", "checkbox", "radio", "switch", "searchbox", "spinbutton", "slider"].includes(k);
  const byId = (el, attr) => (el.getAttribute(attr) || "").split(/\s+/).filter(Boolean).map((i) => el.getRootNode().getElementById?.(i)?.textContent).filter(Boolean).join(" ");
  const label = (el, field) => {
    const own = el.getAttribute("aria-label") || byId(el, "aria-labelledby") || [...(el.labels || [])].map((l) => {
      const c = l.cloneNode(true); c.querySelectorAll("input,select,textarea,option").forEach((x) => x.remove()); return c.textContent; }).join(" ");
    return squash(own || (!field && (el.innerText || el.value)) || el.placeholder || el.title || el.querySelector?.("img[alt]")?.alt || el.alt || el.name || el.id, 90);
  };
  // The question a radio button or checkbox belongs to.
  const group = (el) => {
    const g = el.closest("fieldset,[role=radiogroup],[role=group]");
    return g ? squash(g.getAttribute("aria-label") || byId(g, "aria-labelledby") || g.querySelector("legend")?.textContent, 90) : "";
  };
  const value = (el) => el.localName === "select" ? el.selectedOptions[0]?.text ?? "" : "value" in el && el.localName !== "button" ? el.value : el.isContentEditable ? el.innerText : el.getAttribute("aria-valuetext") || "";
  // Secrets: what is typed in these never leaves the page, even after "show password".
  const hidden = new WeakSet();
  const secretName = /passw|passcode|passphrase|secret|token|api.?key|cvv|cvc|csc|card.?n|cc.?n|ssn|social.?sec|aadha|\botp\b|one.?time|verification.?code|security.?code|\bpin\b|iban|account.?n|seed.?phrase|recovery/i;
  const secret = (el) => {
    if (hidden.has(el)) return true;
    const s = el.type === "password" || /password|^cc-|one-time-code/.test(el.autocomplete || "") ||
      isField(el, kind(el)) && secretName.test([el.name, el.id, el.placeholder, label(el, true)].join(" ").replace(/([a-z])([A-Z])/g, "$1 $2").replace(/_/g, " "));
    if (s) hidden.add(el);
    return s;
  };
  const checked = (el) => "checked" in el ? el.checked : el.getAttribute("aria-checked") === "true";
  const describe = (el, k) => {
    const field = isField(el, k);
    let s = `[${ref(el)}] ${k} "${label(el, field)}"`;
    if (["checkbox", "radio", "switch"].includes(k)) {
      const g = group(el);
      s += (checked(el) ? " CHECKED" : " unchecked") + (g ? ` (${g})` : "");
    } else if (field) {
      const v = value(el);
      s += secret(el) && el.localName !== "select" ? (v ? " (filled, private)" : " empty, private: the user fills this") : v ? ` = "${squash(v, 200)}"` : " empty";
      if (el.localName === "select") {
        const o = [...el.options].map((o) => squash(o.text, 40)).filter(Boolean);
        s += ` options: ${o.slice(0, 25).join(" | ")}${o.length > 25 ? ` | … ${o.length} in all` : ""}`;
      }
      if (el.maxLength > 0 && el.maxLength < 200) s += ` max ${el.maxLength} characters`;
    }
    if (el.required || el.getAttribute("aria-required") === "true") s += " required";
    if (el.disabled || el.getAttribute("aria-disabled") === "true") s += " disabled";
    if (el.readOnly) s += " read-only";
    if (el.getAttribute("aria-expanded")) s += el.getAttribute("aria-expanded") === "true" ? " open" : " closed";
    if (el.getAttribute("aria-selected") === "true" || el.getAttribute("aria-current")) s += " current";
    const bad = el.getAttribute("aria-invalid") === "true" || (v => v && !v.valid && !v.valueMissing)(el.validity);
    if (bad) s += ` INVALID: ${squash(byId(el, "aria-errormessage") || byId(el, "aria-describedby") || el.validationMessage, 100)}`;
    if (el.getRootNode().activeElement === el) s += " focused";
    return s;
  };
  const block = new Set("p div section article li tr h1 h2 h3 h4 h5 h6 form fieldset table ul ol header footer main nav aside br hr dt dd pre blockquote label legend".split(" "));

  function outline(limit) {
    const out = []; let line = "", size = 0, cut = false, frames = 0;
    const flush = () => { line = line.trim(); if (line && out[out.length - 1] !== line && !(out.length && out[out.length - 1][0] === "[" && out[out.length - 1].includes(`"${line}"`))) { out.push(line); size += line.length + 1; } line = ""; };
    const H = innerHeight;
    const near = (el, top) => { const r = el.getBoundingClientRect(); return r.bottom + top > -H * 0.2 && r.top + top < H * 1.4; };
    const walk = (node, top, shown) => {
      if (size > limit) { cut = true; return; }
      if (node.nodeType === 3) { if (shown) { const t = squash(node.data, 400); if (t) line += (line ? " " : "") + t; } return; }
      if (node.nodeType !== 1 && node.nodeType !== 11) return;
      const t = node.localName;
      if (node.nodeType === 1) {
        if (["script", "style", "noscript", "template", "svg", "head"].includes(t) || node.getAttribute("aria-hidden") === "true") return;
        const styledAway = ["checkbox", "radio"].includes(node.type) && node.labels?.length; // custom-drawn boxes hide the real one
        if (!styledAway && !(node.checkVisibility?.({ visibilityProperty: true }) ?? true)) { if (getComputedStyle(node).display !== "contents") return; }
        if (t === "iframe") {
          try { const d = node.contentDocument; if (d?.body) { flush(); walk(d.body, top + node.getBoundingClientRect().top, shown); return; } } catch {}
          if (near(node, top) && node.offsetWidth > 60 && node.offsetHeight > 40) frames++;
          return;
        }
        if (t !== "body") shown = near(node, top);
        const k = kind(node);
        if (k) {
          if (shown || k === "option" || (k === "button" && node.form) || isField(node, k)) {
            flush();
            line = describe(node, k);
            if (out.length && line.includes(`"${out[out.length - 1]}"`)) out.pop(); // its label, just said
            flush();
          }
          return;
        }
        if (block.has(t)) flush();
        if (/^h[1-6]$/.test(t) && shown) line = "#";
      }
      if (node.shadowRoot) walk(node.shadowRoot, top, shown);
      for (const c of t === "slot" ? node.assignedNodes({ flatten: true }) : node.childNodes) walk(c, top, shown);
      if (block.has(t)) flush();
    };
    if (document.body) walk(document.body, 0, true);
    flush();
    // A secret in plain sight would be in a screenshot too.
    const bare = [...document.querySelectorAll("input,textarea")].some((el) => el.type !== "password" && el.type !== "hidden" && el.value && secret(el) && near(el, 0));
    // A large visible canvas holds content (drawings, maps, games) that text alone misses.
    const canvas = [...document.querySelectorAll("canvas")].some((el) => {
      if (!(el.checkVisibility?.({ visibilityProperty: true, opacityProperty: true }) ?? true)) return false;
      const r = el.getBoundingClientRect();
      const w = Math.max(0, Math.min(r.right, innerWidth) - Math.max(r.left, 0));
      const h = Math.max(0, Math.min(r.bottom, innerHeight) - Math.max(r.top, 0));
      return w >= 240 && h >= 180 && w * h >= innerWidth * innerHeight * 0.12;
    });
    const total = document.documentElement.scrollHeight;
    const pos = total > H * 1.2 ? `Scrolled ${Math.round(100 * scrollY / Math.max(1, total - H))}% of a page ${(total / H).toFixed(1)} screens long.` : "";
    return { url: location.href, title: document.title, pos, cut, frames, bare, canvas, text: out.join("\n") };
  }

  const fire = (el, ...types) => types.forEach((t) => el.dispatchEvent(new (win(el).Event)(t, { bubbles: true })));
  const norm = (s) => (s || "").toLowerCase().replace(/[^\p{L}\p{N}]+/gu, " ").trim();
  const set = (el, v) => {
    const proto = win(el)[el.localName === "textarea" ? "HTMLTextAreaElement" : "HTMLInputElement"].prototype;
    Object.getOwnPropertyDescriptor(proto, "value").set.call(el, v); // past any framework wrapper
    fire(el, "input", "change");
  };

  // prepare does what can be done by script, or readies the field for real typing.
  function prepare(id, v) {
    const el = get(id), k = kind(el);
    if (el.disabled || el.readOnly) throw new Error(`"${label(el, true)}" cannot be changed`);
    if (secret(el) && !["checkbox", "radio", "switch"].includes(k)) throw new Error(`"${label(el, true)}" is private: the user or their password manager fills it`);
    if (el.type === "file") throw new Error("choosing files to upload is up to the user");
    el.scrollIntoView({ block: "center", behavior: "instant" });
    if (el.localName === "select") {
      const o = [...el.options], q = norm(v);
      const hit = o.find((x) => norm(x.text) === q || x.value === v) || o.find((x) => norm(x.text).startsWith(q)) || o.find((x) => norm(x.text).includes(q));
      if (!hit || !q) throw new Error(`"${label(el, true)}" has no option like "${v}"`);
      el.focus();
      if (el.multiple) hit.selected = true; else el.value = hit.value, el.selectedIndex = hit.index;
      fire(el, "input", "change");
      return "set";
    }
    if (["checkbox", "radio", "switch"].includes(k)) {
      const want = !["false", "no", "off", "unchecked", "0"].includes(v.toLowerCase().trim());
      return checked(el) === want ? "set" : "click";
    }
    if (["date", "time", "datetime-local", "month", "week", "color", "range"].includes(el.type)) {
      el.focus(); set(el, v);
      if (!el.value || (el.type !== "range" && el.value !== v)) throw new Error(`"${label(el, true)}" wants a ${el.type} such as ${{ date: "2026-12-31", time: "14:30", "datetime-local": "2026-12-31T14:30", month: "2026-12", week: "2026-W52", color: "#ff0000", range: `${el.min || 0} to ${el.max || 100}` }[el.type]}`);
      return "set";
    }
    if (!("value" in el) && !el.isContentEditable) return "click"; // a home-made list: open it
    el.focus();
    if (el.isContentEditable) { const s = win(el).getSelection(), r = el.ownerDocument.createRange(); r.selectNodeContents(el); s.removeAllRanges(); s.addRange(r); }
    else el.select?.();
    return "type";
  }

  function verify(id, v) {
    const el = get(id), got = value(el);
    if (secret(el)) return "";
    if (norm(got) !== norm(v) && !(norm(got).replaceAll(" ", "") === norm(v).replaceAll(" ", ""))) return `"${label(el, true)}" now shows "${squash(got, 80)}"`;
    return el.validity && !el.validity.valid ? `"${label(el, true)}": ${el.validationMessage}` : "";
  }

  // where finds the point to click, or clicks by script if something covers it.
  function where(id) {
    let el = get(id);
    if (["checkbox", "radio"].includes(el.type) && !el.checkVisibility({ visibilityProperty: true, opacityProperty: true })) el = el.labels?.[0] || el;
    el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" });
    const r = [...el.getClientRects()].find((r) => r.width > 1 && r.height > 1);
    if (r) {
      let x = r.left + r.width / 2, y = r.top + r.height / 2;
      const hit = el.getRootNode().elementFromPoint(x, y);
      if (hit && (el.contains(hit) || hit.contains(el) || hit.shadowRoot)) {
        for (let w = win(el); w !== window && w.frameElement; w = w.parent) { const f = w.frameElement.getBoundingClientRect(); x += f.left; y += f.top; }
        return { x, y, name: label(el) };
      }
    }
    el.click();
    return { name: label(el) };
  }

  // quiet resolves once the page has loaded and stopped changing.
  const quiet = (max) => new Promise((ok) => {
    const t0 = performance.now();
    let last = t0;
    const m = new MutationObserver(() => { last = performance.now(); });
    m.observe(document, { subtree: true, childList: true, attributes: true, characterData: true });
    const tick = () => {
      const now = performance.now();
      if ((document.readyState !== "loading" && now - last > 120) || now - t0 > max) { m.disconnect(); ok(document.readyState); } else setTimeout(tick, 20);
    };
    setTimeout(tick, 60);
  });

  function scroll(to) {
    const d = { down: innerHeight * 0.85, up: -innerHeight * 0.85 }[to];
    if (d) scrollBy({ top: d, behavior: "instant" });
    else if (to === "top" || to === "bottom") scrollTo({ top: to === "top" ? 0 : 1e9, behavior: "instant" });
    else {
      const q = norm(to), w = document.createTreeWalker(document.body, 4);
      for (let n; (n = w.nextNode()); ) if (norm(n.data).includes(q) && n.parentElement.checkVisibility()) { n.parentElement.scrollIntoView({ block: "center", behavior: "instant" }); return "found"; }
      throw new Error(`"${to}" is not on this page`);
    }
    return "scrolled";
  }
  const read = () => (document.querySelector("main,article") || document.body).innerText.replace(/\n{3,}/g, "\n\n").slice(0, 12000);

  // entries returns the entry an element belongs to, and those beside it that are built the
  // same way: the largest thing around the element that has others of its kind next to it.
  const links = (el) => [...(el.matches("a[href]") ? [el] : []), ...el.querySelectorAll("a[href]")].filter((a) => /^https?:/.test(a.href));
  function entries(id, alike) {
    let el = get(id), all = [el];
    for (let x = el; x.parentElement && x !== document.body; x = x.parentElement) {
      const kin = [...x.parentElement.children].filter((y) => y.localName === x.localName);
      if (kin.length > all.length) { el = x; all = kin; }
      if (kin.length > 2) break;
    }
    const words = (x) => (x.innerText || "").trim().length;
    return (alike ? all : [el]).map((x) => ({
      link: links(x).sort((p, q) => words(q) - words(p))[0]?.href || "",
      text: [...new Set((x.innerText || "").split("\n").map((t) => squash(t, 200)).filter(Boolean))].slice(0, 10),
    })).filter((x) => x.text.length);
  }
  return { outline, prepare, verify, where, quiet, scroll, read, entries };
})();
