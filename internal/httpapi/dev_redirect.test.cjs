const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const transform = require("./dev_redirect.cjs");

function redirect(port, prefix, path, query) {
  const origin = "http://preview.example";
  const source = '`https://login.example/login?redirectURL=${encodeURIComponent(location.origin)}`';
  const login = vm.runInNewContext(transform(source), {
    window: { __AGENTFLOW_DEV_SERVER__: { port, prefix } },
    location: { origin, href: origin + path + query },
    URL,
  });
  return new URL(login).searchParams.get("redirectURL");
}
for (const [port, entry] of [[8085, "/home"], [8090, "/user/login"]]) {
  test("keeps workspace and test environment on " + port, () => {
    for (const id of ["one", "two"]) {
      const prefix = "/devpreview/run-" + id + "/" + port;
      for (const path of [entry, prefix + entry]) {
        const actual = redirect(port, prefix, path, "?previewEnv=app-local.example&ticket=private#fragment");
        assert.equal(actual, "http://preview.example" + prefix + entry + "?previewEnv=app-local.example&lfLoginReturn=1");
      }
    }
  });
}
test("rejects foreign prefixes and leaves unrelated redirects alone", () => {
  for (const prefix of ["//other.example", "/devpreview/run-a/8090", "/devpreview/run-a/8085/.."]) {
    assert.equal(redirect(8085, prefix, "/home", "?previewEnv=test.local"), "http://preview.example");
  }
  const source = '`?service=${location.origin}`';
  assert.equal(transform(source), source);
});

for (const port of [8085, 8090]) {
  test("stops a rejected callback without sending the user to login again on " + port, () => {
    const prefix = "/devpreview/run-test/" + port;
    const entry = port === 8085 ? "/home" : "/user/login";
    const origin = "https://preview.example";
    let dialogs = 0, requests = 0;
    const context = {
      window: { __AGENTFLOW_DEV_SERVER__: { port, prefix } },
      location: { origin, href: origin + entry + "?previewEnv=app-local.example" },
      URL,
      document: {
        getElementById: () => dialogs > 0,
        createElement: () => ({ querySelector: () => ({}), showModal: () => dialogs++ }),
        body: { appendChild() {} },
      },
      getLoginUrl: () => { requests++; return "https://login.example"; },
    };
    const fail = transform("function clearCache(type) { location.href = type == 1 ? loginUrl() : getLoginUrl(); } clearCache();");
    vm.runInNewContext(fail, context);
    assert.equal(requests, 1);
    assert.equal(dialogs, 0);
    const callback = redirect(port, prefix, entry, "?previewEnv=app-local.example");
    context.location.href = callback;
    vm.runInNewContext(fail, context);
    vm.runInNewContext(fail, context);
    assert.equal(context.location.href, callback);
    assert.equal(requests, 1);
    assert.equal(dialogs, 1);
  });
}
test("store refresh denial reaches the UI without recursive retries", () => {
  const src = "if (status == 400) {} else if (status == 403) { return request(url, options); }";
  const execute = new Function("status", "url", transform(src));
  const denial = execute(403,"https://test.example/api/refreshToken");
  assert.equal(denial.errorKey,403);
  assert.match(denial.message,/切换连锁失败/);
});
