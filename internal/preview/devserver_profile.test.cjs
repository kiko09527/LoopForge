const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
const loader = require("../httpapi/dev_redirect.cjs");
const shim = fs.readFileSync(require.resolve("./devserver_intercept.js"), "utf8");
const trusted = "https://preview.example.org";
const sample = "U_T=" + encodeURIComponent(JSON.stringify({
  userId: "123", name: "Test", businessId: 4, roles: '["example"]', access_token: "private", phone: "private",
}));

function boot({ port = 8085, origin = trusted, config = trusted, top = true, raw = sample, scoped = "", refresh = "", fetch } = {}) {
  const prefix = "/devpreview/run-demo/" + port;
  const namespace = "af_devpreview_run-demo_" + port + "_";
  class Document {
    get cookie() { return raw + "; access_token=private; refresh_token=private; " + namespace + "theme=light" + scoped; }
    set cookie(v) { this.written = v; }
  }
  const document = new Document();
  const window = { fetch, Headers, location: new URL(origin + prefix + "/home?previewEnv=app-local.example") };
  if (top) window.top = window;
  const context = vm.createContext({ window, document, Document, URL, navigator: {}, XMLHttpRequest: class {}, Element: class {} });
  vm.runInContext(shim.replaceAll("__AF_PORT__", String(port))
    .replaceAll("__AF_REFRESH_URL__", JSON.stringify(refresh))
    .replaceAll("__AF_PREFIX__", JSON.stringify(prefix))
    .replaceAll("__AF_COOKIE__", JSON.stringify(namespace))
    .replaceAll("__AF_PROFILE_ORIGIN__", JSON.stringify(config)), context);
  const signature = port === 8090 ? "{ errorCallback } = {}" : "";
  const read = loader(`function getTokenInfo(${signature}) {
    const token = getCookie('U_T');
    return token ? JSON.parse(decodeURIComponent(token)) : {};
  }
  getTokenInfo();`);
  context.getCookie = name => document.cookie.split("; ").find(v => v.startsWith(name + "="))?.slice(name.length + 1);
  const result = vm.runInContext(read, context);
  return { window, document, result: JSON.parse(JSON.stringify(result)), namespace, prefix };
}

for (const port of [8085, 8090]) {
  test("managed preview reads only display fields on " + port, () => {
    const { document, result, namespace, prefix } = boot({ port });
    assert.deepEqual(result, port === 8090
      ? { userId: "123", name: "Test", businessId: 4, roles: '["example"]' }
      : { userId: "123", name: "Test" });
    assert.equal(document.cookie, "theme=light");
    document.cookie = "U_T=; Domain=example.org; Path=/";
    assert.equal(document.written, namespace + "U_T=; Path=" + prefix + "/");
    const scoped = "; " + namespace + "U_T=" + encodeURIComponent('{"userId":"scoped"}');
    assert.deepEqual(boot({ port, scoped }).result, { userId: "scoped" });
  });
}
test("regular, framed, misconfigured and missing-profile previews keep the normal login flow", () => {
  for (const options of [{ port: 3000 }, { config: "" }, { top: false }, { origin: trusted + ".other" },
    { config: "http://preview.example.org", origin: "http://preview.example.org" },
    { raw: "" }, { raw: sample + "; " + sample }, { raw: "U_T=%" }, { raw: "U_T=null" },
    { raw: "U_T=%7B%7D" }, { raw: "U_T=" + encodeURIComponent('{"userId":{}}') }]) {
    assert.deepEqual(boot(options).result, {});
  }
});
test("store selector tolerates absent and malformed optional roles", () => {
  for (const roles of [undefined, "bad json", ["ok", {}]]) {
    const raw = "U_T=" + encodeURIComponent(JSON.stringify({ userId: 4, roles }));
    assert.deepEqual(boot({port: 8090, raw}).result, { userId: 4, roles: "[]" });
  }
});
test("store sends the CSRF header only to its configured refresh URL", async () => {
  const refresh = "https://store-test.example.org/api/refreshToken";
  const init = { method: "POST", body: "{}", credentials: "include",
    headers: {"client-id":"business-app","Content-Type":"application/json; charset=utf-8","X-XSRF-TOKEN":""} };
  const fetch = (_, opts) => opts;
  const options = {port:8090, refresh, fetch, scoped:"; XSRF-TOKEN=sample"};
  const {window, document} = boot(options);
  const request = await window.fetch(refresh,init);
  assert.equal(request.headers.get("X-XSRF-TOKEN"),"sample");
  assert.equal(request.redirect,"error");
  assert.equal(init.headers["X-XSRF-TOKEN"],"");
  assert.equal(document.cookie,"theme=light");
  for (const url of [refresh+"?next=1",refresh+"/other",refresh.replace("store-test","other")]) {
    assert.equal(await window.fetch(url,init), init);
  }
  for (const extra of [{port:8085},{config:""},{top:false},{raw:""},{scoped:""},
    {scoped:"; XSRF-TOKEN=a; XSRF-TOKEN=b"},{refresh:""}]) {
    assert.equal(await boot({...options,...extra}).window.fetch(refresh,init),init);
  }
});
