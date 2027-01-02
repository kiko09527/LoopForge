(function () {
  // Dev server pages run under a path prefix on the platform origin. This
  // keeps their requests, sockets and cookies inside that prefix: root paths
  // and http://localhost:PORT addresses are moved under it, and cookies are
  // namespaced so the page neither sees nor sends platform cookies.
  var root = __AF_PREFIX__;
  var port = String(__AF_PORT__);
  var loc = window.location;
  if (window.__AGENTFLOW_DEV_SERVER__) return;
  window.__AGENTFLOW_DEV_SERVER__ = { prefix: root, port: Number(port) };
  // The two business apps keep non-authoritative display metadata in U_T.
  // Project only public fields before cookie scoping. The gateway still
  // authenticates every API request using browser-managed cookies.
  function profileID(id) {
    return (typeof id === "string" && /^[a-zA-Z0-9_-]{1,80}$/.test(id)) ||
      (Number.isSafeInteger(id) && id > 0);
  }
  function displayProfile() {
    var origin = __AF_PROFILE_ORIGIN__;
    if (!origin || loc.protocol !== "https:" || loc.origin !== origin ||
        (port !== "8085" && port !== "8090") || window.top !== window) return;
    try {
      var entries = document.cookie.split(/;\s*/).filter(function (v) { return v.indexOf("U_T=") === 0; });
      if (entries.length !== 1 || entries[0].length > 4096) return;
      var data = JSON.parse(decodeURIComponent(entries[0].slice(4)));
      var id = data.userId;
      if (!profileID(id)) return;
      var profile = { userId: id };
      if (typeof data.name === "string") profile.name = data.name.slice(0, 100);
      if (port === "8090") {
        // The store selector parses a JSON string, even for accounts with no roles.
        if (profileID(data.businessId)) profile.businessId = data.businessId;
        profile.roles = "[]";
        try {
          var roles = typeof data.roles === "string" ? JSON.parse(data.roles) : data.roles;
          if (Array.isArray(roles) && roles.every(profileID)) profile.roles = JSON.stringify(roles);
        } catch (_) { /* Invalid optional role list. */ }
      }
      return Object.freeze(profile);
    } catch (_) { /* Missing or invalid profile: keep the standard sign-in flow. */ }
  }
  var profile = displayProfile();
  if (profile) window.__AGENTFLOW_DEV_SERVER__.displayProfile = profile;
  // Apps on the same host use identical menu and permission keys. Scope
  // storage by the full workspace path, including port. This prevents key
  // collisions, not access by hostile same-origin code.
  function scopeStorage(name) {
    var storage;
    try { storage = window[name]; } catch (_) { return; }
    if (!storage) return;
    var prefix = "lf:" + root + ":" + (profile ? profile.userId : "guest") + ":";
    // The platform's recovery page runs outside this storage view.
    if (name === "sessionStorage") {
      var hint = new URL(loc.href).searchParams.get("previewEnv");
      if (hint && /^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$/.test(hint)) {
        try { storage.setItem("lf.preview:" + port + ":" + hint, root); } catch (_) {}
      }
    }
    function keys() {
      var list = [];
      for (var i = 0; i < storage.length; i++) {
        var key = storage.key(i);
        if (key && key.indexOf(prefix) === 0) list.push(key.slice(prefix.length));
      }
      return list;
    }
    var api = {
      get length() { return keys().length; },
      key: function (i) { return keys()[i >>> 0] ?? null; },
      getItem: function (k) { return storage.getItem(prefix + k); },
      setItem: function (k, v) { storage.setItem(prefix + k, v); },
      removeItem: function (k) { storage.removeItem(prefix + k); },
      clear: function () { keys().forEach(api.removeItem); }
    };
    var view = new Proxy(Object.create(null), {
      get: function (_, k) {
        if (typeof k !== "string") return undefined;
        return Object.prototype.hasOwnProperty.call(api, k) ? api[k] : api.getItem(k) ?? undefined;
      },
      set: function (_, k, v) { api.setItem(k, v); return true; },
      deleteProperty: function (_, k) { api.removeItem(k); return true; },
      has: function (_, k) { return typeof k === "string" && (k in api || api.getItem(k) !== null); },
      ownKeys: keys,
      getOwnPropertyDescriptor: function (_, k) {
        if (typeof k !== "string") return;
        var value = api.getItem(k);
        if (value !== null) return { value: value, enumerable: true, configurable: true, writable: true };
      }
    });
    Object.defineProperty(window, name, { configurable: true, value: view });
  }
  if (/^\/devpreview\/run-[\w-]+\/(8085|8090)$/.test(root)) {
    scopeStorage("localStorage");
    scopeStorage("sessionStorage");
  }
  var localHosts = { localhost: 1, "127.0.0.1": 1, "0.0.0.0": 1, "[::1]": 1 };
  function inside(path) {
    return path === root || path.indexOf(root + "/") === 0;
  }
  function fix(href) {
    if (href == null || href === "") return href;
    var u;
    try {
      u = new URL(String(href), loc.href);
    } catch (e) {
      return href;
    }
    var socket = u.protocol === "ws:" || u.protocol === "wss:";
    if (!socket && u.protocol !== "http:" && u.protocol !== "https:") return href;
    var changed = false;
    if (localHosts[u.hostname] && (u.port || (socket || u.protocol === "http:" ? "80" : "443")) === port) {
      u = new URL(u.pathname + u.search + u.hash, loc.href);
      if (socket) u.protocol = loc.protocol === "https:" ? "wss:" : "ws:";
      changed = true;
    } else if (socket && u.host === loc.host) {
      changed = false;
    } else if (u.origin !== loc.origin) {
      return href;
    }
    if (!inside(u.pathname)) {
      u.pathname = root + u.pathname;
      changed = true;
    }
    return changed ? u.href : href;
  }
  // Double-submit only the anti-CSRF cookie, never access or refresh credentials.
  // Read it at request time so rotation is respected. Do not expose it via
  // document.cookie, modify the caller's headers or follow redirects with it.
  var refreshURL = typeof __AF_REFRESH_URL__ === "string" ? __AF_REFRESH_URL__ : "";
  var csrfCookies = profile && port === "8090" && refreshURL &&
    Object.getOwnPropertyDescriptor(Document.prototype, "cookie");
  var readCookie = csrfCookies && csrfCookies.get && csrfCookies.get.bind(document);
  var NativeHeaders = window.Headers;
  function storeRefresh(input, init) {
    if (!readCookie || !NativeHeaders || typeof input !== "string" || input !== refreshURL ||
        !/^https:\/\/[a-zA-Z0-9.-]+\/api\/refreshToken$/.test(input) ||
        !init || init.method !== "POST" || init.credentials !== "include" ||
        typeof init.body !== "string") return init;
    var headers = new NativeHeaders(init.headers);
    if (headers.get("X-XSRF-TOKEN") || !headers.has("X-XSRF-TOKEN") ||
        headers.get("client-id") !== "business-app" ||
        !/^application\/json\b/i.test(headers.get("Content-Type") || "")) return init;
    var values = readCookie().split(/;\s*/).filter(function (v) { return v.indexOf("XSRF-TOKEN=") === 0; });
    if (values.length !== 1) return init;
    var value = values[0].slice("XSRF-TOKEN=".length);
    if (!/^[a-zA-Z0-9._~%+/=-]{1,1024}$/.test(value)) return init;
    headers.set("X-XSRF-TOKEN", value);
    return Object.assign({}, init, { headers: headers, redirect: "error" });
  }
  var ofetch = window.fetch;
  if (ofetch) {
    window.fetch = function (input, init) {
      try {
        if (typeof Request !== "undefined" && input instanceof Request) {
          var next = fix(input.url);
          if (next !== input.url) input = new Request(next, input);
        } else if (input != null) {
          input = fix(input instanceof URL ? input.href : input);
        }
      } catch (e) {}
      return ofetch.call(this, input, storeRefresh(input, init));
    };
  }
  var oopen = XMLHttpRequest.prototype.open;
  XMLHttpRequest.prototype.open = function (m, u) {
    if (arguments.length > 1 && u != null) {
      try {
        arguments[1] = fix(u instanceof URL ? u.href : u);
      } catch (e) {}
    }
    return oopen.apply(this, arguments);
  };
  if (navigator.sendBeacon) {
    var obeacon = navigator.sendBeacon.bind(navigator);
    navigator.sendBeacon = function (u, d) {
      return obeacon(fix(u), d);
    };
  }
  if (window.EventSource) {
    var ES = window.EventSource;
    var PatchedES = function (u, o) {
      return new ES(fix(u), o);
    };
    PatchedES.prototype = ES.prototype;
    PatchedES.CONNECTING = ES.CONNECTING;
    PatchedES.OPEN = ES.OPEN;
    PatchedES.CLOSED = ES.CLOSED;
    window.EventSource = PatchedES;
  }
  // Live reload sockets cannot cross the platform yet. A socket that fails
  // makes Vite poll the (reachable) dev server and reload the page forever,
  // so HMR clients get one that simply never connects; the page works and
  // shows edits on refresh.
  function hmrSocket(u, protocols) {
    var list = protocols == null ? [] : [].concat(protocols);
    for (var i = 0; i < list.length; i++) if (/^vite-(hmr|ping)$/.test(String(list[i]))) return true;
    try {
      return /\/_next\/webpack-hmr$/.test(new URL(u).pathname);
    } catch (e) {
      return false;
    }
  }
  if (window.WebSocket) {
    var WS = window.WebSocket;
    var Idle = function (u) {
      var t = typeof EventTarget === "function" ? new EventTarget() : document.createDocumentFragment();
      t.url = String(u);
      t.readyState = 0;
      t.protocol = "";
      t.extensions = "";
      t.bufferedAmount = 0;
      t.binaryType = "blob";
      t.onopen = t.onmessage = t.onerror = t.onclose = null;
      t.send = function () {};
      t.close = function () {
        t.readyState = 3;
      };
      t.CONNECTING = 0;
      t.OPEN = 1;
      t.CLOSING = 2;
      t.CLOSED = 3;
      return t;
    };
    var PatchedWS = function (u, p) {
      var next = fix(u instanceof URL ? u.href : u);
      if (hmrSocket(next, p)) return Idle(next);
      return p === undefined ? new WS(next) : new WS(next, p);
    };
    PatchedWS.prototype = WS.prototype;
    PatchedWS.CONNECTING = WS.CONNECTING;
    PatchedWS.OPEN = WS.OPEN;
    PatchedWS.CLOSING = WS.CLOSING;
    PatchedWS.CLOSED = WS.CLOSED;
    window.WebSocket = PatchedWS;
  }
  // Cookies are namespaced by run and port and kept under the preview
  // prefix, like the gateway does for Set-Cookie: a page writing
  // "sid=1; Path=/" must not leave it at the platform root, where every
  // other preview (and the platform) would see it.
  var cookiePrefix = __AF_COOKIE__;
  function scopeCookie(v) {
    var parts = String(v).split(";");
    var out = [cookiePrefix + parts[0].replace(/^\s+/, "")];
    for (var i = 1; i < parts.length; i++) {
      var attr = parts[i].replace(/^\s+|\s+$/g, "");
      var eq = attr.indexOf("=");
      var name = (eq < 0 ? attr : attr.slice(0, eq)).toLowerCase();
      if (!name || name === "domain") continue;
      if (name === "path") {
        var path = eq < 0 ? "" : attr.slice(eq + 1).replace(/^\s+/, "");
        if (path.charAt(0) !== "/") path = "/";
        if (!inside(path)) path = root + path;
        attr = "Path=" + path;
      }
      out.push(attr);
    }
    return out.join("; ");
  }
  var cookie = Object.getOwnPropertyDescriptor(Document.prototype, "cookie");
  if (cookie && cookie.configurable !== false && cookie.get && cookie.set) {
    Object.defineProperty(document, "cookie", {
      configurable: true,
      get: function () {
        return String(cookie.get.call(document))
          .split(/;\s*/)
          .filter(function (c) {
            return c.indexOf(cookiePrefix) === 0;
          })
          .map(function (c) {
            return c.slice(cookiePrefix.length);
          })
          .join("; ");
      },
      set: function (v) {
        cookie.set.call(document, scopeCookie(v));
      },
    });
  }
  // While the history shim hides the prefix from a booting router, root
  // paths resolve against the bare origin and requests carry no usable
  // Referer, so resource URLs set from script are moved here. Anchors are
  // left alone: routers read them, and the shim routes their clicks.
  var resourceAttrs = { src: 1, href: 1, poster: 1, data: 1 };
  function resource(el, name) {
    var tag = el && el.tagName;
    if (!tag || !resourceAttrs[name]) return false;
    if (name === "href") return tag === "LINK" || tag === "use" || tag === "image";
    return tag !== "A" && tag !== "AREA" && tag !== "FORM" && tag !== "BASE";
  }
  var osetAttribute = Element.prototype.setAttribute;
  Element.prototype.setAttribute = function (name, value) {
    try {
      var lower = String(name).toLowerCase();
      if (resource(this, lower) && typeof value === "string" && value.charAt(0) === "/") value = fix(value);
    } catch (e) {}
    return osetAttribute.call(this, name, value);
  };
  function patchProperty(Ctor, prop) {
    var proto = Ctor && Ctor.prototype;
    var desc = proto && Object.getOwnPropertyDescriptor(proto, prop);
    if (!desc || !desc.set || desc.configurable === false) return;
    Object.defineProperty(proto, prop, {
      configurable: true,
      enumerable: desc.enumerable,
      get: desc.get,
      set: function (value) {
        try {
          if (typeof value === "string" || value instanceof URL) value = fix(String(value));
        } catch (e) {}
        return desc.set.call(this, value);
      },
    });
  }
  [
    [window.HTMLImageElement, "src"],
    [window.HTMLScriptElement, "src"],
    [window.HTMLLinkElement, "href"],
    [window.HTMLSourceElement, "src"],
    [window.HTMLMediaElement, "src"],
    [window.HTMLVideoElement, "poster"],
    [window.HTMLIFrameElement, "src"],
    [window.HTMLTrackElement, "src"],
    [window.HTMLEmbedElement, "src"],
    [window.HTMLObjectElement, "data"],
    [window.HTMLInputElement, "src"],
  ].forEach(function (pair) {
    patchProperty(pair[0], pair[1]);
  });
  var oopenWindow = window.open;
  window.open = function (u) {
    if (arguments.length > 0 && u != null && u !== "") {
      try {
        var target = new URL(fix(u instanceof URL ? u.href : u), loc.href);
        var env = new URL(loc.href).searchParams.get("previewEnv");
        if (target.origin === loc.origin && inside(target.pathname) && env &&
            /^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$/.test(env) && !target.searchParams.has("previewEnv")) {
          target.search += (target.search ? "&" : "?") + "previewEnv=" + env;
        }
        arguments[0] = target.href;
      } catch (e) {}
    }
    return oopenWindow.apply(this, arguments);
  };
})();
