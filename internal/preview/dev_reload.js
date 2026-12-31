// Independent tabs outlive the environment panel. Use the native fetch
// captured before the preview's URL interceptor and the app take over.
(function (root, baseline) {
  if (window.top !== window) return;
  var request = window.fetch.bind(window);
  var timer, busy = false, stopped = false;
  function schedule(delay) {
    clearTimeout(timer);
    if (!stopped && !document.hidden) timer = setTimeout(check, delay);
  }
  async function check() {
    if (busy || stopped || document.hidden) return;
    busy = true;
    var delay = 2000;
    var controller = new AbortController();
    var timeout = setTimeout(function () { controller.abort(); }, 10000);
    try {
      var response = await request(root + "/__lf_build", {
        cache: "no-store", credentials: "same-origin", redirect: "error",
        referrerPolicy: "no-referrer", signal: controller.signal,
      });
      if (response.status === 401 || response.status === 403 || response.status === 410) {
        stopped = true;
        return;
      }
      if (!response.ok) { delay = 6000; return; }
      var state = await response.json();
      if (state.status !== "ready" || !state.hash || document.hidden) return;
      if (baseline && baseline !== state.hash) {
        var path = location.pathname;
        if (path !== root && path.indexOf(root + "/") !== 0) return;
        stopped = true;
        location.reload();
      }
      baseline = state.hash;
    } catch (_) {
      delay = 6000;
    } finally {
      clearTimeout(timeout);
      busy = false;
      schedule(delay);
    }
  }
  document.addEventListener("visibilitychange", function () { schedule(0); });
  schedule(2000);
})(__AF_PREFIX__, __AF_HASH__);
