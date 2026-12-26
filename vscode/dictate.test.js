const test = require("node:test");
const assert = require("node:assert");
const { dictate } = require("./dictate.js");

const f = (name) => ({ name, call: true }), v = (name) => ({ name });
const members = {
  "fmt.": [f("Append"), f("Errorf"), f("Fprint"), f("Fprintf"), f("Fprintln"), f("Print"), f("Printf"), f("Println"), f("Scan"), f("Sprint"), f("Sprintf"), f("Sprintln"), v("Stringer")],
  "os.": [v("Args"), f("Exit"), f("Getenv"), f("ReadFile"), v("Stdin")], "console.": [f("log"), f("error"), f("warn")], "System.": [v("out"), v("err"), f("exit")], "System.out.": [f("print"), f("println"), f("printf")],
  "user.": [v("Name"), f("FullName")], "self.": [v("max_retries")],
};
const run = async (lang, said, more = {}) => {
  const complete = async (p) => members[(/[\w.]+\.$/.exec(p) || [""])[0]] || [];
  const r = await dictate(said, { lang, names: ["maxRetries", "user", "userName", "items", "count", "result", "x", "getUserById"], complete, statement: true, ...more });
  return r;
};

const cases = {
  go: {
    "fmt dot print line": "fmt.Println($0)", "f and t dot print line": "fmt.Println($0)", "F M T dot print line": "fmt.Println($0)", "Fmt.Println": "fmt.Println($0)", "FMT dot println hello world.": 'fmt.Println("hello world")', "format dot print ln quote Hello World": 'fmt.Println("Hello World")',
    "fmt dot print line user name": "fmt.Println(userName)", "fmt dot print f open paren": "fmt.Printf($0)", "fmt dot print lane": "fmt.Println($0)", "write fmt dot print line": "fmt.Println($0)",
    "only write fmt dot print ln": "fmt.Println($0)", "and print Hello World inside it": 'fmt.Println("Hello World")', "print user name": "fmt.Println(userName)", "print max retries": "fmt.Println(maxRetries)",
    "if error is not nil": "if err != nil {\n\treturn err$0\n}", "if err not equal to nil": "if err != nil {\n\treturn err$0\n}", "if max retries is greater than five": "if maxRetries > 5 {\n\t$0\n}",
    "create a function called parse config": "func parseConfig() {\n\t$0\n}", "function add with a int and b int returning int": "func add(a int, b int) int {\n\t$0\n}", "func main": "func main() {\n\t$0\n}",
    "define a struct called binary tree": "type BinaryTree struct {\n\t$0\n}", "for i from zero to ten": "for i := 0; i < 10; i++ {\n\t$0\n}", "for each item in items": "for _, item := range items {\n\t$0\n}",
    "retry limit colon equals twenty five": "retryLimit := 25", "count plus equals one": "count += 1", "count plus plus": "count++", "return user dot name": "return user.Name", "return nil comma err": "return nil, err",
    "result equals get user by id open paren five close paren": "result = getUserById(5)", "set count to zero": "count = 0", "comment this is a test": null, "comment retries once": "// Retries once", "to do handle errors": "// TODO: handle errors",
    "os dot get env quote HOME": 'os.Getenv("HOME")', "var retry limit int equals five": "var retryLimit int = 5", "user dot full name dot": "user.FullName().", "break": "break", "variable total equals zero": "total := 0", "camel some new thing": "someNewThing",
    // these are requests, not code
    "print this file": null, "create a function that reverses a string": null, "add a class for a cache": null, "set the theme to dark": null, "if you see an error fix it": null, "go to the main function": null, "open user service dot go": null,
    "for the next step open Spotify": null, "fmt dot format": null, "play some music": null, "return to the previous file": null, "import the users from the csv file": null, "make max retries five": null, "undo": null, "what does fmt dot print line do": null,
    "define a class": null, "close this and open the readme dot md": null, "run git status and commit": null, "rename count to total": null, "let's edit the function": null, "is this equal to the other one": null,
  },
  python: {
    "print hello world": 'print("hello world")', "def get user name with self and id": "def get_user_name(self, id):\n\t$0", "for i in range ten": "for i in range(10):\n\t$0", "class user service": "class UserService:\n\t$0",
    "if user is not none": "if user is not None:\n\t$0", "self dot max retries equals five": "self.max_retries = 5", "retry limit equals five": null, "if count equals equals five and x is less than ten": "if count == 5 and x < 10:\n\t$0", "return true": "return True",
  },
  java: {
    "public static void main": "public static void main(String[] args) {\n\t$0\n}", "public static with main string arcs": "public static void main(String[] args) {\n\t$0\n}", "public static with mainstream arcs": "public static void main(String[] args) {\n\t$0\n}",
    "system dot out dot print line quote hello": 'System.out.println("hello");', "private int retry limit equals three": "private int retryLimit = 3;", "string full name equals user dot full name": "String fullName = user.FullName($0);", "return count": "return count;", "print hello": 'System.out.println("hello");',
    "for int i equals zero": null, "class binary tree": "public class BinaryTree {\n\t$0\n}",
  },
  typescript: {
    "console dot log user": "console.log(user);", "const total count equals five": "const totalCount = 5;", "function load user with id string": "function loadUser(id: string) {\n\t$0\n}", "for each item in items": "for (const item of items) {\n\t$0\n}", "if count is greater than five": "if (count > 5) {\n\t$0\n}",
  },
};
for (const [lang, list] of Object.entries(cases)) for (const [said, want] of Object.entries(list)) {
  test(`${lang}: ${said}`, async () => { const r = await run(lang, said); assert.strictEqual(r.sure ? r.text : null, want, JSON.stringify(r)); });
}
test("continuing after a dot or a paren", async () => {
  assert.strictEqual((await run("go", "print line", { after: ".", start: "fmt." })).text, "Println($0)");
  assert.strictEqual((await run("go", "Println hello there", { after: ".", start: "fmt." })).text, 'Println("hello there")');
  assert.strictEqual((await run("go", "quote hello there", { after: "(", start: "fmt.Println(", statement: false })).text, '"hello there"');
  assert.ok(!(await run("go", "open spotify", { after: ".", start: "fmt." })).sure);
});
test("dictation mode writes new names, but still not unknown members", async () => {
  assert.strictEqual((await run("python", "retry limit equals five", { force: true })).text, "retry_limit = 5");
  assert.ok(!(await run("go", "fmt dot format", { force: true })).sure);
  assert.ok((await run("go", "fmt dot format")).stuck);
});
