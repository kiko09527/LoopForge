// A webpack pre-loader used only in the preview sandbox. The SPA history
// shim can hide the workspace prefix before the application checks login.
module.exports = function previewLoginLoader(source) {
  function previewReturnURL() {
    const ctx = window.__AGENTFLOW_DEV_SERVER__;
    const env = new URL(location.href).searchParams.get("previewEnv");
    if (!ctx || !/^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$/.test(env || "")) return location.origin;
    const match = /^\/devpreview\/run-[\w-]+\/(8085|8090)$/.exec(ctx.prefix);
    if (!match || Number(match[1]) !== ctx.port) return location.origin;
    const entry = ctx.port === 8085 ? "/home" : "/user/login";
    return location.origin + ctx.prefix + entry + "?previewEnv=" + encodeURIComponent(env);
  }
  return source.replace(
    /(\?redirectURL=\$\{encodeURIComponent\()location\.origin(\)\})/g,
    (_, before, after) => before + "(" + previewReturnURL.toString().replace(/\s+/g, " ") + ")()" + after,
  );
};
