// Heimdall Operations Board client script: theme toggle, instant ledger filter/search, and live SSE stream.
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

  // Instant filter tabs & keyboard-accessible search on the change ledger.
  var rowsBody = document.getElementById("changeRows");
  if (rowsBody) {
    var rows = Array.prototype.slice.call(rowsBody.querySelectorAll("tr"));
    var tabs = Array.prototype.slice.call(document.querySelectorAll(".tab[data-filter]"));
    var search = document.getElementById("changeSearch");
    var countEl = document.getElementById("rowCount");
    var emptyEl = document.getElementById("noMatches");
    var activeFilter = "all";

    var applyFilter = function () {
      var q = search ? search.value.trim().toLowerCase() : "";
      var visible = 0;
      rows.forEach(function (tr) {
        var gate = (tr.getAttribute("data-gate") || "").toLowerCase();
        var hay = (tr.getAttribute("data-search") || "").toLowerCase();
        var matchTab =
          activeFilter === "all" ||
          (activeFilter === "blocked" && gate === "blocked") ||
          (activeFilter === "green" && (gate === "green" || gate === "passed")) ||
          (activeFilter === "active" && gate !== "blocked" && gate !== "green" && gate !== "passed");
        var matchQuery = !q || hay.indexOf(q) !== -1;
        var show = matchTab && matchQuery;
        tr.hidden = !show;
        if (show) { visible++; }
      });
      if (countEl) {
        countEl.textContent = visible === rows.length ? rows.length + " total" : visible + " of " + rows.length;
      }
      if (emptyEl) {
        emptyEl.hidden = visible !== 0;
      }
    };

    tabs.forEach(function (btn) {
      btn.addEventListener("click", function () {
        activeFilter = btn.getAttribute("data-filter") || "all";
        tabs.forEach(function (b) { b.setAttribute("aria-pressed", b === btn ? "true" : "false"); });
        applyFilter();
      });
    });
    if (search) {
      search.addEventListener("input", applyFilter);
      document.addEventListener("keydown", function (ev) {
        if (ev.key === "/" && document.activeElement !== search && !ev.metaKey && !ev.ctrlKey) {
          ev.preventDefault();
          search.focus();
        }
      });
    }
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
