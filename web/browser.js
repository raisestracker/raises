/* Raises browser error reporter. No dependencies; safe to load on any page.
 * <script src="https://raises.dev/browser.js" data-key="raises_browser_..." data-release="v123" async></script>
 * Sends only the error name, message, stack, page path (no query or hash),
 * release and user agent. Never reads cookies, storage, forms or full URLs. */
(function () {
  "use strict";
  try {
    var script = document.currentScript;
    if (!script || window.__raisesBrowser) return;
    var key = script.getAttribute("data-key");
    if (!key) return;
    window.__raisesBrowser = true;
    var endpoint = script.getAttribute("data-endpoint") ||
      script.src.replace(/^(https?:\/\/[^\/]+).*$/, "$1") + "/v1/browser/errors";
    var url = endpoint + "?key=" + encodeURIComponent(key);
    var release = String(script.getAttribute("data-release") || "").slice(0, 64);
    var MAX = 10, sent = 0, seen = {};
    var EXT = /(chrome|moz|safari|safari-web|ms-browser)-extension:\/\/|webkit-masked-url:\/\//i;

    var text = function (v, n) {
      try { return String(v == null ? "" : v).slice(0, n); } catch (_) { return ""; }
    };
    // Drop ?query and #fragment from every URL-like token, keeping :line:col.
    var strip = function (s) {
      return s.replace(/\S+/g, function (t) {
        var i = t.search(/[?#]/);
        if (i < 0) return t;
        var head = t.slice(0, i);
        if (head.indexOf("://") < 0 && head.indexOf("@/") < 0 && !/^[(@]*\//.test(head)) return t;
        var tail = t.slice(i).match(/(?::\d+){1,2}\)?$/);
        return head + (tail ? tail[0] : "");
      });
    };

    var report = function (kind, err, fallback) {
      try {
        if (sent >= MAX) return;
        var name = "Error", message = fallback, stack = "";
        if (err && typeof err === "object") {
          name = text(err.name || "Error", 100);
          message = err.message != null ? err.message : fallback;
          stack = err.stack;
        } else if (err !== undefined && err !== null) {
          name = kind === "unhandledrejection" ? "UnhandledRejection" : "Error";
          message = err;
        }
        message = strip(text(message, 1000));
        stack = strip(text(stack, 8000));
        if (!stack && /^\s*(uncaught\s+)?script error\.?\s*$/i.test(message)) return;
        if (EXT.test(stack) || EXT.test(message)) return;
        var sig = name + "|" + message + "|" + stack.split("\n").slice(0, 2).join("|");
        if (seen[sig]) return;
        seen[sig] = 1;
        sent++;
        var body = JSON.stringify({
          kind: kind, name: name, message: message, stack: stack,
          path: text(location.pathname, 300), release: release,
          ua: text(navigator.userAgent, 256)
        });
        if (navigator.sendBeacon && navigator.sendBeacon(url, body)) return;
        if (window.fetch) {
          fetch(url, {
            method: "POST", body: body, keepalive: true, credentials: "omit",
            headers: { "Content-Type": "text/plain" }
          })["catch"](function () {});
        }
      } catch (_) { /* reporting must never break the page */ }
    };

    window.addEventListener("error", function (e) {
      try {
        if (!e || !e.message && !e.error) return; // resource load errors
        var err = e.error;
        if (!err && e.filename) {
          err = { name: "Error", message: e.message, stack: e.filename + ":" + e.lineno + ":" + e.colno };
        }
        report("error", err, e.message);
      } catch (_) {}
    });
    window.addEventListener("unhandledrejection", function (e) {
      try { report("unhandledrejection", e && e.reason, "Unhandled promise rejection"); } catch (_) {}
    });
  } catch (_) {}
})();
