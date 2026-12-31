// Independent tabs outlive the environment panel. Use the native fetch
// captured before the preview's URL interceptor and the app take over.
(function (root, baseline) {
  if (window.top !== window) return;
  var request = window.fetch.bind(window);
  var timer, busy = false, stopped = false;
  var host, previous = "", minimized = false;
  // Injected before the document charset declaration. Keep strings ASCII-safe.
  function render(state) {
    var failed = state.status === "error";
    if (!failed && state.status !== "building") {
      if (host) host.remove();
      host = null;
      previous = "";
      minimized = false;
      return;
    }
    var details = failed ? state.diagnostic || "\u8bf7\u5728\u5f00\u53d1\u73af\u5883\u4e2d\u67e5\u770b\u5de5\u7a0b\u65e5\u5fd7\u3002" : "";
    if (host && previous === details && host.isConnected) return;
    if (host) host.remove();
    if (previous !== details) minimized = false;
    previous = details;
    host = document.createElement("div");
    host.style.cssText = "all:initial;position:fixed;top:16px;right:16px;z-index:2147483647";
    var shadow = host.attachShadow({mode:"open"});
    var card = document.createElement("section");
    card.style.cssText = "background:#181b21;color:white;border-radius:10px;box-shadow:0 4px 24px #0005;padding:12px 16px;font:14px/1.6 system-ui;max-width:min(800px,85vw);border-top:4px solid " + (failed ? "#fc5353" : "#65aaff");
    card.setAttribute("role", failed ? "alert" : "status");
    card.textContent = failed ? "\u7f16\u8bd1\u5931\u8d25" : "\u6b63\u5728\u7f16\u8bd1\u2026";
    if (failed) {
      card.style.color = "#ff9696";
      var toggle = document.createElement("button");
      toggle.style.cssText = "margin-left:24px;background:transparent;color:white;border:1px solid #888;border-radius:5px;cursor:pointer;padding:4px 10px";
      toggle.textContent = minimized ? "\u5c55\u5f00\u9519\u8bef" : "\u6536\u8d77";
      toggle.onclick = function () {
        minimized = !minimized;
        host.remove();
        render(state);
      };
      card.appendChild(toggle);
      if (!minimized) {
        var pre = document.createElement("pre");
        pre.style.cssText = "max-height:65vh;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;color:#fff;user-select:text;font:14px/1.55 monospace";
        pre.textContent = details;
        card.appendChild(pre);
      }
    }
    shadow.appendChild(card);
    document.documentElement.appendChild(host);
  }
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
        render({});
        stopped = true;
        return;
      }
      if (!response.ok) { delay = 6000; return; }
      var state = await response.json();
      render(state);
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
