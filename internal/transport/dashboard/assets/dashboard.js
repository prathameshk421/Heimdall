// Heimdall Operations Board client script: theme toggle (synced with localStorage) and live SSE event stream.
// The server sends one "change" event for each new log event; this script only sets textContent (strict CSP).
(function () {
  "use strict";

  // Theme toggle (matches site/js/site.js light/dark storage key).
  try {
    var saved = localStorage.getItem("theme");
    if (saved === "dark" || saved === "light") {
      document.documentElement.dataset.theme = saved;
    }
  } catch (e) {}

  var themeBtn = document.getElementById("themeBtn");
  if (themeBtn) {
    themeBtn.addEventListener("click", function () {
      var cur = document.documentElement.dataset.theme;
      var prefersDark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
      var isDark = cur === "dark" || (!cur && prefersDark);
      var next = isDark ? "light" : "dark";
      document.documentElement.dataset.theme = next;
      try { localStorage.setItem("theme", next); } catch (e) {}
    });
  }

  var live = document.getElementById("live");
  var status = document.getElementById("live-status");
  if (!live || !window.EventSource) {
    if (status) {
      status.textContent = "Live updates are not available in this browser. Reload to see new events.";
    }
    return;
  }

  var timeline = document.getElementById("timeline");
  var state = document.getElementById("state");
  var gate = document.getElementById("gate");
  var version = document.getElementById("version");

  function cell(text, cls) {
    var td = document.createElement("td");
    if (cls) { td.className = cls; }
    td.textContent = text;
    return td;
  }

  function addRow(item) {
    if (!timeline || timeline.querySelector('tr[data-version="' + item.version + '"]')) {
      return;
    }
    var row = document.createElement("tr");
    row.setAttribute("data-version", String(item.version));
    row.appendChild(cell(String(item.version), "mono num"));
    row.appendChild(cell(item.at, "mono"));
    row.appendChild(cell(item.type, "mono"));
    row.appendChild(cell(item.actor));
    row.appendChild(cell(item.note));
    timeline.appendChild(row);
  }

  var url = live.getAttribute("data-stream") + "?after=" + encodeURIComponent(live.getAttribute("data-after"));
  var source = new EventSource(url);

  source.addEventListener("open", function () {
    status.textContent = "Live updates: connected";
  });

  source.addEventListener("error", function () {
    status.textContent = "Live updates: reconnecting";
  });

  source.addEventListener("change", function (ev) {
    var item;
    try {
      item = JSON.parse(ev.data);
    } catch (err) {
      status.textContent = "Live updates: one event could not be read. Reload the page.";
      return;
    }
    addRow(item);
    if (state) { state.textContent = item.state; }
    if (gate) {
      gate.textContent = item.gate;
      gate.setAttribute("data-status", item.gate);
    }
    if (version) { version.textContent = String(item.version); }
    live.setAttribute("data-after", String(item.version));
  });
})();
