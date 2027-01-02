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
    return location.origin + ctx.prefix + entry + "?previewEnv=" + encodeURIComponent(env) + "&lfLoginReturn=1";
  }
  // Only the application's own failed auth check should stop navigation.
  // A successful callback must still run the normal application bootstrap.
  function stopRepeatedLogin() {
    const ctx = window.__AGENTFLOW_DEV_SERVER__;
    const query = new URL(location.href).searchParams;
    if (!ctx || query.get("lfLoginReturn") !== "1" || !query.has("previewEnv")) return false;
    if (document.getElementById("lf-login-error")) return true;
    const dialog = document.createElement("dialog");
    dialog.id = "lf-login-error";
    dialog.innerHTML = '<h2>当前分支预览未能登录</h2><p>登录后，预览页仍未获取到登录状态。已停止自动跳转，无需重复验证。</p><p>请联系平台管理员检查测试登录回调和预览域名配置。</p><button type="button">关闭预览</button>';
    dialog.querySelector("button").onclick = () => window.close();
    document.body.appendChild(dialog);
    dialog.showModal();
    return true;
  }
  const redirect = /location\.href\s*=\s*type\s*==\s*1\s*\?\s*loginUrl\(\)\s*:\s*getLoginUrl\(\)\s*;/g;
  // The managed apps both decode U_T in getTokenInfo. Keep any scoped
  // profile first, and leave the normal unauthenticated path untouched.
  const profileRead = /(function getTokenInfo\([^)]*\)\s*\{\s*const token = getCookie\(['"]U_T['"]\);)/;
  // The store client recursively resubmits rejected POSTs without a limit.
  // Let its existing callback display a single denial instead.
  source = source.replace(/(else if\s*\(status == 403\)\s*\{)\s*return request\(url, options\);/, `$1
        return { errorKey: 403, message: url.includes('/api/refreshToken')
          ? '切换连锁失败（403），登录服务拒绝刷新，请检查测试账号和预览配置'
          : '请求被拒绝（403），请检查登录状态和操作权限' };`);
  return source.replace(profileRead, `$1
    if (!token && window.__AGENTFLOW_DEV_SERVER__ && window.__AGENTFLOW_DEV_SERVER__.displayProfile) {
      return { ...window.__AGENTFLOW_DEV_SERVER__.displayProfile };
    }`).replace(redirect, statement =>
    "if (!(" + stopRepeatedLogin.toString() + ")()) { " + statement + " }"
  ).replace(
    /(\?redirectURL=\$\{encodeURIComponent\()location\.origin(\)\})/g,
    (_, before, after) => before + "(" + previewReturnURL.toString().replace(/\s+/g, " ") + ")()" + after,
  );
};
