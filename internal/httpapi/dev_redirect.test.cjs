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
        assert.equal(actual, "http://preview.example" + prefix + entry + "?previewEnv=app-local.example");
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
