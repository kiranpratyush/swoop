const test = require("node:test");
const assert = require("node:assert");
const { nearest, starter, spot, runtimes } = require("./brainink.js");

test("lines are found where they went", () => {
  const now = ["int a = 10;", "", "int b = 20;", "int a = 10;", "}"];
  const at = (text, near) => nearest(now.length, (i) => now[i], text, near);
  assert.equal(at(["int a = 10;"], 4), 3);
  assert.equal(at(["int a = 10;"], 1), 0);
  assert.equal(at(["int b = 20;", "int a = 10;"], 0), 2);
  assert.equal(at(["not there at all"], 1), 1);
  assert.equal(at(["}"], 0), 0); // a brace says nothing
  assert.equal(at(undefined, 2), 2);
});

test("a spot", () => {
  assert.equal(spot({ path: "/a.c" }), "/a.c");
  assert.equal(spot({ path: "/a.c", line: 3, last: 3 }), "/a.c:3");
  assert.equal(spot({ path: "/a.c", line: 3, last: 9 }), "/a.c:3-9");
});

test("Windows goes through WSL", () => {
  let [p, a] = starter({ path: "C:\\src\\a b.c", line: 3 }, "win32");
  assert.equal(p, "wsl.exe");
  assert.deepEqual([a[0], a.at(-1)], ["-e", "C:\\src\\a b.c:3"]);
  for (const host of ["wsl.localhost", "wsl$"]) {
    [p, a] = starter({ path: `\\\\${host}\\Ubuntu-24.04\\home\\me\\a.c`, line: 3, last: 5 }, "win32");
    assert.deepEqual([a[0], a[1], a.at(-1)], ["-d", "Ubuntu-24.04", "/home/me/a.c:3-5"]);
  }
});

test("only WSL looks further than the runtime directory", () => {
  const dir = require("node:fs").mkdtempSync(require("node:path").join(require("node:os").tmpdir(), "swoop-"));
  assert.deepEqual(runtimes({ XDG_RUNTIME_DIR: dir }), [dir]);
  assert.equal(runtimes({ XDG_RUNTIME_DIR: dir, WSL_DISTRO_NAME: "Ubuntu" })[0], dir);
  require("node:fs").rmdirSync(dir);
});
