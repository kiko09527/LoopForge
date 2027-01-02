const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

function storage() {
  const m = new Map();
  return {
    get length() { return m.size; },
    key: i => [...m.keys()][i] ?? null,
    setItem: (k,v) => m.set(k,String(v)),
    getItem: k => m.get(k) ?? null,
    removeItem: k => m.delete(k),
  };
}
function open(port, run, localStorage) {
  const root = "/devpreview/run-" + run + "/" + port;
  const location = new URL("https://preview.example" + root + "/home?previewEnv=local.example");
  const set = (_, title, url) => { if (url != null) location.href = new URL(url, location).href; };
  const timers = [];
  const window = { location, localStorage, sessionStorage: storage(), open: u => u,
    history: { pushState: set, replaceState: set }, addEventListener() {} };
  const context = vm.createContext({window, Document: class {}, Element: class {}, navigator: {},
    XMLHttpRequest: class {}, URL, document: {get baseURI(){return location.href;}}, setTimeout: fn => timers.push(fn)});
  for (const file of ["devserver_intercept.js", "history_shim.js"]) {
    vm.runInContext(fs.readFileSync(require.resolve("./" + file), "utf8")
      .replaceAll("__AF_PREFIX__", JSON.stringify(root)).replaceAll("__AF_PORT__", String(port))
      .replaceAll("__AF_COOKIE__", '"test_"').replaceAll("__AF_ROUTED__", "true")
      .replaceAll("__AF_PROFILE_ORIGIN__", '""'), context);
  }
  return { window, root, flush: () => timers.splice(0).forEach(fn => fn()) };
}
test("menu and permission keys stay with one run and service", () => {
  const raw = storage();
  raw.setItem("menuData","platform");
  const a = open(8085,"a",raw).window.localStorage;
  const b = open(8090,"a",raw).window.localStorage;
  const c = open(8085,"b",raw).window.localStorage;
  assert.equal(a.getItem("menuData"),null);
  a.menuData = "portrait";
  b.setItem("menuData","store");
  assert.equal(c.length,0);
  assert.equal(open(8085,"a",raw).window.localStorage.getItem("menuData"),"portrait");
  assert.deepEqual(Object.keys(a),["menuData"]);
  b.clear();
  assert.equal(a.menuData,"portrait");
  assert.equal(raw.getItem("menuData"),"platform");
});
for (const port of [8085,8090]) test("keep test host during route changes on " + port, () => {
  const {window:w, root, flush} = open(port,"a",storage());
  w.history.pushState({}, "", "/portrait?x=a%20b#tab");
  assert.equal(w.location.search,"?x=a%20b&previewEnv=local.example");
  flush();
  assert.equal(w.location.pathname,root + "/portrait");
  assert.equal(w.location.hash,"#tab");
  w.history.replaceState({}, "", "/indexPage");
  flush();
  assert.equal(w.location.href,w.location.origin + root + "/indexPage?previewEnv=local.example");
  assert.equal(w.open("/detail"),w.location.origin + root + "/detail?previewEnv=local.example");
  assert.equal(w.open("https://other.example/login"),"https://other.example/login");
});
