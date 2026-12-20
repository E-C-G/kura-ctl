// Graphiques d'usage : chaque <canvas class="chart" data-usage="URL"> reçoit une courbe.
// data-stack="bucket" : une série empilée par bucket (vue d'ensemble) ; sinon les trois
// grandeurs d'un bucket. Aucun script en ligne (CSP script-src 'self'). Les couleurs sont
// les variables de app.css (--c1 à --c7, --muted, --line) : elles suivent le thème sombre.
(function () {
  "use strict";
  var MIN_DAYS = 7; // en dessous, pas de courbe : un cadre presque vide n'apprend rien

  function theme() {
    var cs = getComputedStyle(document.documentElement);
    var v = function (n) { return cs.getPropertyValue(n).trim(); };
    var series = [];
    for (var i = 1; i <= 7; i++) series.push(v("--c" + i));
    return { series: series, text: v("--muted"), grid: v("--line") };
  }
  // alpha ajoute une transparence à une couleur #rrggbb lue dans les variables.
  function alpha(c, a) { return /^#[0-9a-f]{6}$/i.test(c) ? c + a : c; }

  function empty(canvas, text) {
    var p = document.createElement("p");
    p.className = "muted chart-empty";
    p.textContent = text;
    canvas.replaceWith(p);
  }

  function draw(canvas) {
    if (canvas.dataset.drawn || typeof Chart === "undefined") return;
    canvas.dataset.drawn = "1";
    fetch(canvas.dataset.usage, { credentials: "same-origin" })
      .then(function (r) { return r.json(); })
      .then(function (rows) {
        if (!rows.length) { empty(canvas, "Pas encore de statistique."); return; }
        var days = [], seen = {};
        rows.forEach(function (r) { if (!seen[r.day]) { seen[r.day] = 1; days.push(r.day); } });
        if (days.length < MIN_DAYS) {
          empty(canvas, "Pas encore assez de jours pour une courbe (" + days.length + " jour" + (days.length > 1 ? "s" : "") + " relevé" + (days.length > 1 ? "s" : "") + ").");
          return;
        }
        var t = theme(), palette = t.series;
        var datasets;
        if (canvas.dataset.stack === "bucket") {
          var by = {};
          rows.forEach(function (r) { (by[r.bucket] = by[r.bucket] || {})[r.day] = r.padded_gb + r.deleted_gb; });
          datasets = Object.keys(by).sort().map(function (b, i) {
            return { label: b, data: days.map(function (d) { return by[b][d] || 0; }), fill: i === 0 ? "origin" : "-1",
              borderColor: palette[i % palette.length], backgroundColor: alpha(palette[i % palette.length], "33"), pointRadius: 0, tension: 0.2 };
          });
        } else {
          var pick = function (k) { return rows.map(function (r) { return r[k]; }); };
          datasets = [
            { label: "Facturé (Go)", data: pick("padded_gb"), borderColor: palette[0], backgroundColor: alpha(palette[0], "22"), fill: true, pointRadius: 0, tension: 0.2 },
            { label: "Données (Go)", data: pick("raw_gb"), borderColor: palette[1], pointRadius: 0, tension: 0.2 },
            { label: "Supprimé encore facturé (Go)", data: pick("deleted_gb"), borderColor: palette[2], pointRadius: 0, tension: 0.2 }
          ];
        }
        new Chart(canvas, {
          type: "line",
          data: { labels: days, datasets: datasets },
          options: {
            responsive: true, animation: false, interaction: { mode: "index", intersect: false },
            scales: { y: { stacked: canvas.dataset.stack === "bucket", beginAtZero: true, title: { display: true, text: "Go", color: t.text },
                           ticks: { color: t.text }, grid: { color: t.grid } },
                      x: { ticks: { maxTicksLimit: 12, color: t.text }, grid: { color: t.grid } } },
            plugins: { legend: { position: "bottom", labels: { color: t.text } } }
          }
        });
      })
      .catch(function () { canvas.replaceWith(document.createTextNode("Graphique indisponible.")); });
  }

  function scan(root) { (root || document).querySelectorAll("canvas.chart[data-usage]").forEach(draw); }
  document.addEventListener("DOMContentLoaded", function () { scan(); });
  document.addEventListener("htmx:load", function (e) { scan(e.target); });
})();

// Page d'un bucket : onglets (EVO-35). Sans script, toutes les sections s'affichent l'une
// sous l'autre ; avec, un onglet à la fois. Une ancre de section (#sauvegarde, #cles,
// #fiche, #retirer) ouvre l'onglet qui la contient ; flèches, Début et Fin au clavier.
(function () {
  "use strict";
  function init(root) {
    (root || document).querySelectorAll("nav.tabs").forEach(function (nav) {
      if (nav.dataset.ready) return;
      nav.dataset.ready = "1";
      var links = [].slice.call(nav.querySelectorAll('a[href^="#onglet-"]'));
      var panels = links.map(function (a) { return document.getElementById(a.getAttribute("href").slice(1)); });
      if (!links.length || panels.indexOf(null) >= 0) return;
      nav.setAttribute("role", "tablist");
      nav.classList.add("js");
      links.forEach(function (a, i) {
        a.setAttribute("role", "tab");
        a.id = "tab-" + panels[i].id;
        a.setAttribute("aria-controls", panels[i].id);
        panels[i].setAttribute("role", "tabpanel");
        panels[i].setAttribute("aria-labelledby", a.id);
        panels[i].removeAttribute("aria-label");
      });
      function show(i, focus) {
        links.forEach(function (a, j) {
          var on = i === j;
          a.setAttribute("aria-selected", on ? "true" : "false");
          a.tabIndex = on ? 0 : -1;
          a.classList.toggle("on", on);
          panels[j].hidden = !on;
        });
        if (focus) links[i].focus();
      }
      function target() {
        var h = decodeURIComponent(location.hash.slice(1));
        return h ? document.getElementById(h) : null;
      }
      function fromHash() {
        var el = target();
        var i = el ? panels.indexOf(el.closest(".tabpanel")) : -1;
        return i < 0 ? 0 : i;
      }
      function follow() {
        show(fromHash());
        var el = target();
        if (el && !el.classList.contains("tabpanel")) el.scrollIntoView();
      }
      links.forEach(function (a, i) {
        a.addEventListener("click", function (e) {
          e.preventDefault();
          show(i);
          history.replaceState(history.state, "", location.pathname + location.search + (i ? "#" + panels[i].id : ""));
        });
        a.addEventListener("keydown", function (e) {
          var n = links.length, j = null;
          if (e.key === "ArrowRight") j = (i + 1) % n;
          else if (e.key === "ArrowLeft") j = (i - 1 + n) % n;
          else if (e.key === "Home") j = 0;
          else if (e.key === "End") j = n - 1;
          if (j !== null) { e.preventDefault(); show(j, true); }
        });
      });
      follow();
      window.addEventListener("hashchange", function () { if (document.body.contains(nav)) follow(); });
    });
  }
  document.addEventListener("DOMContentLoaded", function () { init(); });
  document.addEventListener("htmx:load", function (e) { init(e.target); });
})();

// Fiche de restauration : bouton « Imprimer » (aucun script en ligne). La console note
// d'abord l'impression (empreinte de la page) ; si ce que décrit la page a changé depuis
// son affichage, elle refuse et la page dit de la recharger.
document.addEventListener("click", function (e) {
  var b = e.target.closest && e.target.closest("button.print");
  if (!b) return;
  e.preventDefault();
  var form = b.closest("form.print-mark");
  var status = document.querySelector(".print-status");
  if (!form) { window.print(); return; }
  b.disabled = true;
  fetch(form.action, { method: "POST", credentials: "same-origin", body: new URLSearchParams(new FormData(form)),
    headers: { "X-CSRF-Token": form.elements.csrf.value } })
    .then(function (r) {
      if (r.ok) {
        if (status) status.hidden = true;
        window.print();
        return;
      }
      return r.text().then(function (t) {
        if (status) { status.textContent = t.trim() || "Impression non notée : recharger la page."; status.hidden = false; }
      });
    })
    .catch(function () {
      if (status) { status.textContent = "Impression non notée : console injoignable. Recharger la page."; status.hidden = false; }
    })
    .then(function () { b.disabled = false; });
});
