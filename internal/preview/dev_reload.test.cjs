const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");
const source = fs.readFileSync(require.resolve("./dev_reload.js"), "utf8");

function tab(root, framed = false) {
  let next, visibility, reply, reloads = 0;
  let host;
  function element() {
    return {style:{}, children:[], setAttribute() {},
      appendChild(child) { this.children.push(child); },
      attachShadow() { return this.shadow = element(); },
      remove() { host = null; this.isConnected = false; }};
  }
  const document = {createElement: element, documentElement: {
    appendChild(node) { host = node; host.isConnected = true; }
  }, hidden: false, addEventListener(_, cb) { visibility = cb; }};
  const window = {fetch: async (url, options) => {
    assert.equal(url, root + "/__lf_build");
    assert.equal(options.cache, "no-store");
    return {status: reply.statusCode || 200, ok: !reply.statusCode, json: async () => reply};
  }};
  if (!framed) window.top = window;
  const location = {pathname: root + "/home", reload() { reloads++; }};
  vm.runInNewContext(source, {
    __AF_PREFIX__: root, __AF_HASH__: "a", window, document, location, AbortController,
    setTimeout(cb, ms) { if (ms !== 10000) next = cb; return cb; },
    clearTimeout(id) { if (id === next) next = null; },
  });
  return {
    async tick(state) { reply = state; const cb = next; next = null; if (cb) await cb(); return reloads; },
    hide(hidden) { document.hidden = hidden; visibility(); },
    card: () => host?.shadow.children[0],
    active: () => !!next,
  };
}

test("refresh only the changed build after successful compilation", async () => {
  const a = tab("/devpreview/run-a/8085");
  const b = tab("/devpreview/run-b/8085");
  const store = tab("/devpreview/run-a/8090");
  for (const state of [{status:"building"}, {status:"error"}, {statusCode:502}, {status:"ready", hash:"a"}]) {
    assert.equal(await a.tick(state), 0);
  }
  assert.equal(await a.tick({status:"ready", hash:"b"}), 1);
  assert.equal(a.active(), false);
  for (const other of [b,store]) assert.equal(await other.tick({status:"ready", hash:"a"}), 0);
});
test("background tabs catch up, iframes and expired workspaces do not poll", async () => {
  const root = "/devpreview/run-x/8090";
  assert.equal(tab(root,true).active(),false);
  const a = tab(root);
  a.hide(true);
  assert.equal(a.active(),false);
  a.hide(false);
  assert.equal(await a.tick({status:"ready",hash:"updated"}),1);
  for (const statusCode of [401,403,410]) {
    const b = tab(root);
    await b.tick({statusCode});
    assert.equal(b.active(),false);
  }
});
test("build errors are selectable text, stay collapsed and clear on recovery", async () => {
  const a = tab("/devpreview/run-a/8085");
  await a.tick({status:"building"});
  assert.match(a.card().textContent,/正在编译/);
  const error = {status:"error",diagnostic:"index.js (1:14) <script>"};
  await a.tick(error);
  assert.equal(a.card().children[1].textContent,error.diagnostic);
  a.card().children[0].onclick();
  await a.tick(error);
  assert.equal(a.card().children.length,1);
  a.card().children[0].onclick();
  assert.equal(a.card().children[1].textContent,error.diagnostic);
  assert.equal(await a.tick({status:"ready",hash:"a"}),0);
  assert.equal(a.card(),undefined);
});
