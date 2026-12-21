// tamk install page: theme preference and honest download state.
// Loaded in <head> so a saved theme applies before first paint; the
// rest waits for the DOM. No progress is simulated: the browser owns
// the download, this only says it started and what to do next.
(function () {
  "use strict";
  var KEY = "tamk-install-theme";
  var saved = null;
  try { saved = window.localStorage.getItem(KEY); } catch (e) { /* private mode */ }
  if (saved === "light" || saved === "dark") {
    document.documentElement.setAttribute("data-theme", saved);
  }

  function effectiveTheme() {
    var chosen = document.documentElement.getAttribute("data-theme");
    if (chosen) return chosen;
    return window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }

  document.addEventListener("DOMContentLoaded", function () {
    var toggle = document.getElementById("theme-toggle");
    var label = document.getElementById("theme-toggle-label");
    function paintToggle() {
      var dark = effectiveTheme() === "dark";
      toggle.setAttribute("aria-pressed", dark ? "true" : "false");
      label.textContent = dark ? "Tema claro" : "Tema escuro";
    }
    paintToggle();
    toggle.addEventListener("click", function () {
      var next = effectiveTheme() === "dark" ? "light" : "dark";
      document.documentElement.setAttribute("data-theme", next);
      try { window.localStorage.setItem(KEY, next); } catch (e) { /* private mode */ }
      paintToggle();
    });

    var download = document.getElementById("download");
    var status = document.getElementById("status");
    download.addEventListener("click", function () {
      download.classList.add("is-downloading");
      status.innerHTML = "<strong>Download iniciado.</strong> Quando terminar, toque na notificação do download para abrir o arquivo e instalar.";
      window.setTimeout(function () {
        download.classList.remove("is-downloading");
      }, 4000);
    });
  });
})();
