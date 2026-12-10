/* ==========================================================================
   hoshi-api — Luminous Celestial Observatory Runtime
   Per-module gemstone accents, bespoke icons, backlit specimen, spline chart
   ========================================================================== */
(function () {
  "use strict";

  const API_PREFIX = (window.__HOSHI_API_PREFIX__ || "/api/v1").replace(/\/+$/, "");
  const THEME_KEY = "hoshi-api-theme";
  const LANG_KEY = "hoshi-api-lang";
  const DICT = window.HOSHI_I18N || {};

  // Curated gemstone accents & crisp inline SVG icons per module
  const GEM_CYCLE = ["indigo", "coral", "gold", "teal"];
  const MODULE_THEME = {
    image:     { gem: "indigo", colorVar: "var(--indigo)", softVar: "var(--indigo-soft)" },
    music:     { gem: "coral",  colorVar: "var(--coral)",  softVar: "var(--coral-soft)" },
    tidbit:    { gem: "gold",   colorVar: "var(--gold)",   softVar: "var(--gold-soft)" },
    translate: { gem: "teal",   colorVar: "var(--teal)",   softVar: "var(--teal-soft)" },
  };

  function moduleTheme(id, idx) {
    if (MODULE_THEME[id]) return MODULE_THEME[id];
    const g = GEM_CYCLE[(idx || 0) % GEM_CYCLE.length];
    return { gem: g, colorVar: `var(--${g})`, softVar: `var(--${g}-soft)` };
  }

  function moduleIconSVG(id) {
    switch (id) {
      case "image":
        return `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="M21 15.5l-4.8-4.8a1.5 1.5 0 0 0-2.1 0L6 18.8"/></svg>`;
      case "music":
        return `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="M9 18V6l11-2v12"/><circle cx="6.5" cy="18" r="2.5"/><circle cx="17.5" cy="16" r="2.5"/></svg>`;
      case "tidbit":
        return `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l1.9 5.7L19.5 10.5l-5.6 1.8L12 18l-1.9-5.7L4.5 10.5l5.6-1.8L12 3z"/><path d="M18.5 4.5v2.5M17.25 5.75h2.5"/></svg>`;
      case "translate":
        return `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6h9M8.5 4v2M5.5 6c.6 3.2 2.4 5.8 5.2 7.5M11 6c-.7 3.1-2.5 5.7-5.5 7.5"/><path d="M13 19l3.5-9 3.5 9M14.2 16h4.6"/></svg>`;
      default:
        return `<svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round"><polygon points="12 3 20 7.5 20 16.5 12 21 4 16.5 4 7.5 12 3"/><path d="M12 12l8-4.5M12 12v9M12 12L4 7.5"/></svg>`;
    }
  }

  function moduleWatermarkSVG(id) {
    switch (id) {
      case "image":
        return `<svg class="folio-watermark" viewBox="0 0 120 120" fill="none" aria-hidden="true"><rect x="14" y="20" width="92" height="76" rx="10" stroke="currentColor" stroke-width="1.2"/><circle cx="42" cy="46" r="9" stroke="currentColor" stroke-width="1.2"/><path d="M22 86l26-26 18 16 14-14 22 24" stroke="currentColor" stroke-width="1.2"/></svg>`;
      case "music":
        return `<svg class="folio-watermark" viewBox="0 0 120 120" fill="none" aria-hidden="true"><circle cx="60" cy="60" r="46" stroke="currentColor" stroke-width="1.1"/><circle cx="60" cy="60" r="32" stroke="currentColor" stroke-width="1" stroke-dasharray="4 5"/><circle cx="60" cy="60" r="14" stroke="currentColor" stroke-width="1.2"/><circle cx="60" cy="60" r="3" fill="currentColor"/></svg>`;
      case "tidbit":
        return `<svg class="folio-watermark" viewBox="0 0 120 120" fill="none" aria-hidden="true"><path d="M60 12L67 53L108 60L67 67L60 108L53 67L12 60L53 53Z" stroke="currentColor" stroke-width="1.2"/><circle cx="60" cy="60" r="34" stroke="currentColor" stroke-width="0.9" stroke-dasharray="3 6"/></svg>`;
      case "translate":
        return `<svg class="folio-watermark" viewBox="0 0 120 120" fill="none" aria-hidden="true"><circle cx="60" cy="60" r="44" stroke="currentColor" stroke-width="1.1"/><ellipse cx="60" cy="60" rx="22" ry="44" stroke="currentColor" stroke-width="1"/><line x1="16" y1="60" x2="104" y2="60" stroke="currentColor" stroke-width="1"/><path d="M24 38c14 6 58 6 72 0M24 82c14-6 58-6 72 0" stroke="currentColor" stroke-width="0.9"/></svg>`;
      default:
        return `<svg class="folio-watermark" viewBox="0 0 120 120" fill="none" aria-hidden="true"><polygon points="60 14 102 38 102 82 60 106 18 82 18 38" stroke="currentColor" stroke-width="1.1"/></svg>`;
    }
  }

  const state = {
    lang: detectInitialLang(),
    view: "overview",
    meta: null,
    health: null,
    stats: null,
    recent: [],
    activityFilter: "all",
    selectedModId: null,
    selectedEpId: null,
    paramValues: {},
    outputTab: "preview",
    lastResult: null,
    specimenImageURL: "",
    specimenTidbitCat: "",
  };

  /* ── Helpers ──────────────────────────────────────────────────────── */

  function detectInitialLang() {
    const saved = localStorage.getItem(LANG_KEY);
    if (saved && DICT[saved]) return saved;
    for (const raw of (navigator.languages || [navigator.language || "zh-TW"])) {
      const l = String(raw || "").toLowerCase();
      if (l.startsWith("zh-cn") || l.startsWith("zh-hans")) return "zh-CN";
      if (l.startsWith("zh")) return "zh-TW";
      if (l.startsWith("ja")) return "ja";
      if (l.startsWith("en")) return "en";
    }
    return "zh-TW";
  }

  function t(key) {
    return (DICT[state.lang] && DICT[state.lang][key]) ||
      (DICT["zh-TW"] && DICT["zh-TW"][key]) || key;
  }

  function loc(mapObj, fallback) {
    if (!mapObj || typeof mapObj !== "object") return fallback || "";
    return mapObj[state.lang] || mapObj["zh-TW"] || mapObj["en"] || Object.values(mapObj)[0] || fallback || "";
  }

  function esc(str) {
    return String(str == null ? "" : str)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  function safeURL(raw) {
    if (!raw) return "";
    try {
      const u = new URL(raw, location.origin);
      if (u.protocol === "http:" || u.protocol === "https:") return raw;
    } catch (_) {}
    return "";
  }

  function fmtNum(n) {
    return new Intl.NumberFormat(state.lang === "en" ? "en-US" : state.lang).format(Number(n) || 0);
  }

  function fmtBytes(b) {
    const n = Number(b) || 0;
    if (n <= 0) return "—";
    const units = ["B", "KB", "MB", "GB"];
    let idx = 0, val = n;
    while (val >= 1024 && idx < units.length - 1) { val /= 1024; idx++; }
    return (idx === 0 ? val.toFixed(0) : val.toFixed(1)) + " " + units[idx];
  }

  function fmtDuration(sec) {
    const s = Number(sec) || 0;
    if (s <= 0) return "";
    return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0");
  }

  function fmtTime(iso) {
    if (!iso) return "—";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  }

  function fmtDateTime(iso) {
    if (!iso) return "—";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleString([], { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit" });
  }

  let toastTimer = null;
  function showToast(msg) {
    const el = document.getElementById("toast");
    if (!el) return;
    el.textContent = msg;
    el.classList.add("show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => el.classList.remove("show"), 2200);
  }

  async function copyText(text) {
    try {
      await navigator.clipboard.writeText(text);
      showToast(t("common.copied"));
    } catch (_) {
      showToast(text);
    }
  }

  function highlightJSON(obj) {
    const raw = esc(JSON.stringify(obj, null, 2));
    return raw.replace(
      /(&quot;(?:\\u[a-zA-Z0-9]{4}|\\[^u]|[^\\&])*&quot;)(\s*:)?|\b(true|false|null)\b|-?\d+(?:\.\d*)?(?:[eE][+\-]?\d+)?/g,
      function (match, str, colon, boolVal) {
        if (str) return colon ? `<span class="json-key">${str}</span>${colon}` : `<span class="json-str">${str}</span>`;
        if (boolVal) return `<span class="json-bool">${match}</span>`;
        return `<span class="json-num">${match}</span>`;
      }
    );
  }

  /* ── Theme & Language ─────────────────────────────────────────────── */

  const darkMQ = window.matchMedia("(prefers-color-scheme: dark)");

  function applyTheme(mode) {
    const m = mode || localStorage.getItem(THEME_KEY) || "auto";
    const isDark = m === "dark" || (m === "auto" && darkMQ.matches);
    document.documentElement.setAttribute("data-theme", isDark ? "dark" : "light");
    document.querySelectorAll("[data-theme-mode]").forEach(btn => {
      btn.classList.toggle("active", btn.dataset.themeMode === m);
    });
  }

  function applyI18n() {
    document.documentElement.setAttribute("lang", state.lang);
    document.querySelectorAll("[data-i18n]").forEach(el => {
      el.textContent = t(el.dataset.i18n);
    });
    const metaEl = document.getElementById("specimenTidbitMeta");
    if (metaEl) {
      metaEl.textContent = state.specimenTidbitCat
        ? `${t("specimen.tidbit")} · ${state.specimenTidbitCat}`
        : t("specimen.tidbit");
    }
    const sel = document.getElementById("langSelect");
    if (sel) sel.value = state.lang;
    renderAll();
  }

  /* ── View Routing ─────────────────────────────────────────────────── */

  function setView(viewName) {
    const allowed = ["overview", "studio", "status", "activity"];
    const next = allowed.includes(viewName) ? viewName : "overview";
    state.view = next;
    document.querySelectorAll(".view").forEach(v => {
      v.classList.toggle("active", v.id === "view-" + next);
    });
    document.querySelectorAll(".nav-link").forEach(a => {
      a.classList.toggle("active", a.dataset.view === next);
    });
    if (next === "overview") { fetchStats(); fetchHealth(); }
    if (next === "activity") fetchRecent();
    if (next === "status") fetchHealth();
    window.scrollTo({ top: 0, behavior: "instant" });
  }

  function syncViewFromHash() {
    const raw = (location.hash || "#overview").replace(/^#/, "").split("?")[0];
    setView(raw || "overview");
  }

  /* ── Data Fetching ────────────────────────────────────────────────── */

  async function apiGet(path) {
    const res = await fetch(API_PREFIX + path, { headers: { Accept: "application/json" } });
    if (!res.ok) throw new Error("HTTP " + res.status);
    return res.json();
  }

  async function fetchMeta() {
    state.meta = await apiGet("/meta");
    if (!state.selectedModId && state.meta.modules && state.meta.modules.length > 0) {
      const firstMod = state.meta.modules[0];
      state.selectedModId = firstMod.id;
      if (firstMod.endpoints && firstMod.endpoints.length > 0) {
        selectEndpoint(firstMod.id, firstMod.endpoints[0].id);
      }
    }
  }

  async function fetchHealth() {
    try {
      state.health = await apiGet("/health");
      renderTelemetryAndStatus();
    } catch (_) {}
  }

  async function fetchStats() {
    try {
      state.stats = await apiGet("/stats");
      renderStats();
    } catch (_) {}
  }

  async function fetchRecent() {
    try {
      const q = state.activityFilter && state.activityFilter !== "all"
        ? `?module=${encodeURIComponent(state.activityFilter)}&limit=50`
        : "?limit=50";
      const data = await apiGet("/recent" + q);
      state.recent = data.items || [];
      renderActivity();
    } catch (_) {}
  }

  /* ── Living Overview Specimen Showcase ────────────────────────────── */

  async function loadSpecimenImage() {
    const mods = (state.meta && state.meta.modules) || [];
    if (!mods.some(m => m.id === "image")) return;

    const imgEl = document.getElementById("specimenImg");
    const fallbackEl = document.getElementById("specimenFallback");
    const tagEl = document.getElementById("specimenTag");
    const nameEl = document.getElementById("specimenName");
    const metaEl = document.getElementById("specimenMeta");

    try {
      let query = "?category=desktop&delivery=json";
      const imgHealth = state.health && state.health.modules && state.health.modules.image;
      const srcs = imgHealth && imgHealth.details && imgHealth.details.sources;
      if (Array.isArray(srcs)) {
        const localSrc = srcs.find(s => s.local_count > 0 && s.healthy);
        if (localSrc) query += "&source=" + encodeURIComponent(localSrc.name);
      }

      const data = await apiGet("/image/random" + query);
      const it = data && data.item;
      if (!it) return;

      const src = safeURL(it.url);
      if (tagEl) tagEl.textContent = `${it.category} · ${it.source}`;
      if (nameEl) nameEl.textContent = it.name || it.id;
      if (metaEl) metaEl.textContent = fmtBytes(it.size_bytes);

      if (src && imgEl) {
        state.specimenImageURL = src;
        const probe = new Image();
        probe.referrerPolicy = "no-referrer";
        probe.onload = () => {
          imgEl.src = src;
          imgEl.hidden = false;
          if (fallbackEl) fallbackEl.hidden = true;
        };
        probe.onerror = () => {
          imgEl.hidden = true;
          if (fallbackEl) fallbackEl.hidden = false;
        };
        probe.src = src;
      }
      fetchStats();
    } catch (_) {}
  }

  async function loadSpecimenTidbit() {
    const mods = (state.meta && state.meta.modules) || [];
    const box = document.getElementById("specimenTidbitBox");
    if (!mods.some(m => m.id === "tidbit")) {
      if (box) box.hidden = true;
      return;
    }
    if (box) box.hidden = false;

    const textEl = document.getElementById("specimenTidbitText");
    const metaEl = document.getElementById("specimenTidbitMeta");
    const srcEl = document.getElementById("specimenTidbitSource");
    try {
      const data = await apiGet(`/tidbit/random?lang=${encodeURIComponent(state.lang)}`);
      const it = data && data.item;
      if (!it) return;
      state.specimenTidbitCat = it.category || "";
      if (textEl) textEl.textContent = it.content;
      if (metaEl) metaEl.textContent = `${t("specimen.tidbit")} · ${it.category}`;
      if (srcEl) srcEl.textContent = it.source ? `— ${it.source}` : "";
      fetchStats();
    } catch (_) {}
  }

  async function bootstrap() {
    const baseEl = document.getElementById("heroBaseURL");
    if (baseEl) baseEl.textContent = location.origin + API_PREFIX;

    await Promise.allSettled([fetchMeta(), fetchHealth(), fetchStats(), fetchRecent()]);
    renderAll();
    loadSpecimenImage();
    loadSpecimenTidbit();
  }

  /* ── Renderers ────────────────────────────────────────────────────── */

  function renderAll() {
    renderTelemetryAndStatus();
    renderStats();
    renderCatalog();
    renderStudioSidebar();
    renderStudioStage();
    renderActivityFilters();
    renderActivity();
  }

  function statusBadgeHTML(status) {
    const st = status || "down";
    const cls = st === "ok" ? "badge-ok"
      : st === "degraded" ? "badge-degraded"
      : "badge-down";
    return `<span class="badge ${cls}"><span class="dot dot-${esc(st)}"></span>${esc(t("state." + st))}</span>`;
  }

  function renderTelemetryAndStatus() {
    const ver = (state.meta && state.meta.version) || "dev";
    const navVer = document.getElementById("navVersion");
    const footVer = document.getElementById("footerVersion");
    if (navVer) navVer.textContent = ver;
    if (footVer) footVer.textContent = ver;

    const h = state.health;
    if (!h) return;

    const overall = h.status || "ok";
    const heroSt = document.getElementById("heroStatus");
    if (heroSt) {
      heroSt.innerHTML = `<span class="dot dot-${esc(overall)}"></span><span>${esc(t("state." + overall))}</span>`;
    }

    const cl = h.cluster || { nodes_online: 1, nodes_total: 1 };
    const heroUpd = document.getElementById("heroUpdatedAt");
    if (heroUpd) heroUpd.textContent = fmtTime(h.timestamp);

    const mods = (state.meta && state.meta.modules) || [];
    const modHealth = h.modules || {};
    const modEntries = Object.entries(modHealth);
    const healthyCount = modEntries.filter(([, rep]) => rep && rep.status === "ok").length;

    const heroServices = document.getElementById("heroServices");
    if (heroServices) heroServices.textContent = `${healthyCount} / ${modEntries.length}`;

    const banner = document.getElementById("statusBanner");
    if (banner) {
      banner.innerHTML = `
        <div><dt>${esc(t("status.overall"))}</dt><dd>${statusBadgeHTML(overall)}</dd></div>
        <div><dt>${esc(t("status.nodes"))}</dt><dd class="mono">${esc(cl.nodes_online)} / ${esc(cl.nodes_total)}</dd></div>
        <div><dt>${esc(t("status.healthy"))}</dt><dd class="mono">${esc(healthyCount)} / ${esc(modEntries.length)}</dd></div>
        <div><dt>${esc(t("status.updated"))}</dt><dd class="mono">${esc(fmtTime(h.timestamp))}</dd></div>
      `;
    }

    const listEl = document.getElementById("statusModuleList");
    if (listEl) {
      if (!modEntries.length) {
        listEl.innerHTML = `<p class="muted">${esc(t("common.noData"))}</p>`;
      } else {
        listEl.innerHTML = modEntries.map(([id, rep], idx) => {
          const desc = mods.find(m => m.id === id);
          const title = desc ? loc(desc.title, id) : id;
          const mt = moduleTheme(id, idx);
          const details = rep.details || {};
          let subText = "";
          if (details.catalog_items != null) subText = `${fmtNum(details.catalog_items)} ${t("status.unitItems")}`;
          else if (details.total_items != null) subText = `${fmtNum(details.total_items)} ${t("status.unitItems")}`;
          else if (details.max_chars != null) subText = t("status.unitMaxChars").replace("{n}", fmtNum(details.max_chars));
          const epCount = desc && Array.isArray(desc.endpoints) ? desc.endpoints.length : 0;
          return `
            <article class="health-card" data-gem="${esc(mt.gem)}">
              ${moduleWatermarkSVG(id)}
              <div class="health-card-top">
                <div class="health-card-id">
                  <span class="mod-medallion" style="color:${mt.colorVar};background:${mt.softVar}">${moduleIconSVG(id)}</span>
                  <div class="health-card-name">${esc(title)}</div>
                </div>
                <div>${statusBadgeHTML(rep.status)}</div>
              </div>
              <div class="health-card-metric">
                <span class="health-metric-val mono">${esc(subText || "—")}</span>
                ${epCount ? `<span class="badge badge-${esc(mt.gem)}">${epCount} ${esc(t("status.unitEndpoints"))}</span>` : ""}
              </div>
            </article>
          `;
        }).join("");
      }
    }

    const srcGrid = document.getElementById("statusSourcesGrid");
    if (srcGrid) {
      const cards = [];
      let modIdx = 0;
      for (const [id, rep] of modEntries) {
        const desc = mods.find(m => m.id === id);
        const modLabel = desc ? loc(desc.title, id) : id;
        const mt = moduleTheme(id, modIdx++);
        const srcs = rep && rep.details && Array.isArray(rep.details.sources) ? rep.details.sources : [];
        for (const s of srcs) {
          cards.push(`
            <article class="source-tile" data-gem="${esc(mt.gem)}">
              <div class="source-tile-head">
                <span class="badge badge-${esc(mt.gem)}">${esc(modLabel)}</span>
                ${statusBadgeHTML(s.healthy ? "ok" : "degraded")}
              </div>
              <div class="source-tile-name mono">${esc(s.name)}</div>
              <div class="source-tile-count mono">
                <span>${fmtNum(s.item_count)}</span>
                <span class="source-tile-unit">${esc(t("status.unitItems"))}</span>
              </div>
            </article>
          `);
        }
      }
      srcGrid.innerHTML = cards.length
        ? cards.join("")
        : `<p class="muted">${esc(t("common.noData"))}</p>`;
    }
  }

  function renderStats() {
    const st = state.stats;
    if (!st) return;

    const kpiTotal = document.getElementById("kpiTotal");
    const kpiToday = document.getElementById("kpiToday");
    if (kpiTotal) kpiTotal.textContent = fmtNum(st.total_calls);
    if (kpiToday) kpiToday.textContent = fmtNum(st.today_calls);

    renderConstellationTrend(st.daily_trend || []);
    renderModuleShares(st.global || {}, st.total_calls || 0);
    renderCatalog();
  }

  function renderConstellationTrend(days) {
    const wrap = document.getElementById("trendChart");
    const peakEl = document.getElementById("trendPeak");
    const readout = document.getElementById("trendHoverReadout");
    if (!wrap) return;
    if (!days.length) {
      wrap.innerHTML = `<div class="empty-state">${esc(t("common.noData"))}</div>`;
      return;
    }

    const maxVal = Math.max(1, ...days.map(d => d.total || 0));
    if (peakEl) peakEl.textContent = `${t("trend.peak")} ${fmtNum(maxVal)}`;

    const w = 640, h = 150;
    const padL = 12, padR = 12, padT = 18, padB = 26;
    const innerW = w - padL - padR;
    const innerH = h - padT - padB;
    const stepX = days.length > 1 ? innerW / (days.length - 1) : innerW;

    const pts = days.map((d, i) => ({
      x: padL + i * stepX,
      y: padT + innerH - ((d.total || 0) / maxVal) * innerH,
      day: d.day,
      total: d.total || 0,
    }));

    let linePath = `M ${pts[0].x.toFixed(1)} ${pts[0].y.toFixed(1)}`;
    for (let i = 0; i < pts.length - 1; i++) {
      const p0 = pts[i], p1 = pts[i + 1];
      const cx = ((p0.x + p1.x) / 2).toFixed(1);
      linePath += ` C ${cx} ${p0.y.toFixed(1)}, ${cx} ${p1.y.toFixed(1)}, ${p1.x.toFixed(1)} ${p1.y.toFixed(1)}`;
    }
    const baseY = (padT + innerH).toFixed(1);
    const midY = (padT + innerH * 0.5).toFixed(1);
    const areaPath = `${linePath} L ${pts[pts.length - 1].x.toFixed(1)} ${baseY} L ${pts[0].x.toFixed(1)} ${baseY} Z`;

    const nodes = pts.map((p, i) => {
      const showLabel = i === 0 || i === pts.length - 1 || i % 3 === 0;
      return `
        <g data-pt-idx="${i}" style="cursor:pointer">
          <circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="12" fill="transparent"/>
          ${p.total > 0 ? `<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="7.5" fill="var(--gold)" opacity="0.22"/>` : ""}
          <circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${p.total > 0 ? 3.5 : 2.1}" fill="${p.total > 0 ? "var(--gold-bright)" : "var(--line-strong)"}">
            <title>${esc(p.day)}: ${fmtNum(p.total)}</title>
          </circle>
          ${showLabel ? `<text class="chart-axis-text" x="${p.x.toFixed(1)}" y="${h - 4}" text-anchor="middle">${esc((p.day || "").slice(5))}</text>` : ""}
        </g>
      `;
    }).join("");

    wrap.innerHTML = `
      <svg class="chart-svg" viewBox="0 0 ${w} ${h}" role="img" aria-label="14 day call trajectory">
        <defs>
          <linearGradient id="hoshiSplineStroke" x1="0" y1="0" x2="1" y2="0">
            <stop offset="0%" stop-color="var(--indigo)"/>
            <stop offset="55%" stop-color="var(--teal)"/>
            <stop offset="100%" stop-color="var(--gold-bright)"/>
          </linearGradient>
          <linearGradient id="hoshiTrendWash" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stop-color="var(--gold)" stop-opacity="0.32"/>
            <stop offset="65%" stop-color="var(--indigo)" stop-opacity="0.10"/>
            <stop offset="100%" stop-color="var(--indigo)" stop-opacity="0.0"/>
          </linearGradient>
        </defs>
        <line x1="${padL}" y1="${midY}" x2="${w - padR}" y2="${midY}" stroke="var(--line)" stroke-dasharray="3 5" stroke-width="1"/>
        <line x1="${padL}" y1="${baseY}" x2="${w - padR}" y2="${baseY}" stroke="var(--line-strong)" stroke-width="1"/>
        <path d="${areaPath}" fill="url(#hoshiTrendWash)"/>
        <path d="${linePath}" fill="none" stroke="url(#hoshiSplineStroke)" stroke-width="2.2" stroke-linecap="round"/>
        ${nodes}
      </svg>
    `;

    wrap.querySelectorAll("[data-pt-idx]").forEach(g => {
      g.addEventListener("mouseenter", () => {
        const pt = pts[Number(g.dataset.ptIdx)];
        if (pt && readout) readout.textContent = `${pt.day} — ${fmtNum(pt.total)} ${t("trend.unitCalls")}`;
      });
      g.addEventListener("mouseleave", () => {
        if (readout) readout.textContent = t("trend.sub");
      });
    });
  }

  function renderModuleShares(globalMap, total) {
    const el = document.getElementById("moduleShareList");
    if (!el) return;
    const mods = (state.meta && state.meta.modules) || [];
    const entries = mods.map((m, idx) => ({
      id: m.id,
      title: loc(m.title, m.id),
      count: Number(globalMap[m.id] || 0),
      theme: moduleTheme(m.id, idx),
    })).sort((a, b) => b.count - a.count);

    if (!entries.length) {
      el.innerHTML = `<p class="muted">${esc(t("common.noData"))}</p>`;
      return;
    }

    el.innerHTML = entries.map(e => {
      const pct = total > 0 ? Math.round((e.count / total) * 100) : 0;
      return `
        <div>
          <div class="share-head">
            <span class="share-label">
              <span class="share-swatch" style="background:${e.theme.colorVar}"></span>
              <span>${esc(e.title)}</span>
            </span>
            <span class="mono muted">${fmtNum(e.count)} · ${pct}%</span>
          </div>
          <div class="share-track">
            <div class="share-fill" style="width:${pct}%;background:${e.theme.colorVar}"></div>
          </div>
        </div>
      `;
    }).join("");
  }

  function renderCatalog() {
    const grid = document.getElementById("moduleCatalog");
    if (!grid) return;
    const mods = (state.meta && state.meta.modules) || [];
    const globalStats = (state.stats && state.stats.global) || {};

    if (!mods.length) {
      grid.innerHTML = `<p class="muted">${esc(t("common.noData"))}</p>`;
      return;
    }

    grid.innerHTML = mods.map((m, idx) => {
      const num = String(idx + 1).padStart(2, "0");
      const calls = globalStats[m.id] || 0;
      const eps = (m.endpoints || []).slice(0, 3);
      const mt = moduleTheme(m.id, idx);
      return `
        <article class="mod-folio" data-gem="${esc(mt.gem)}">
          ${moduleWatermarkSVG(m.id)}
          <div>
            <div class="folio-head">
              <div class="folio-head-left">
                <span class="mod-medallion">${moduleIconSVG(m.id)}</span>
                <div>
                  <span class="folio-kicker mono"><span class="folio-index">${num}</span> · ${esc(m.category)}</span>
                </div>
              </div>
              <span class="badge badge-${esc(mt.gem)}">v${esc(m.version)}</span>
            </div>
            <h3 class="folio-title">${esc(loc(m.title, m.id))}</h3>
            <p class="folio-summary">${esc(loc(m.summary, ""))}</p>
            <div class="folio-endpoints">
              ${eps.map(ep => `
                <button type="button" class="ep-chip" data-jump-mod="${esc(m.id)}" data-jump-ep="${esc(ep.id)}">
                  ${esc(ep.method)} ${esc(ep.path)}
                </button>
              `).join("")}
            </div>
          </div>
          <div class="folio-foot">
            <span class="mono muted">${esc(t("catalog.calls"))} · <strong style="color:var(--ink)">${fmtNum(calls)}</strong></span>
            <button type="button" class="folio-cta" data-jump-mod="${esc(m.id)}" data-jump-ep="${esc(eps[0] ? eps[0].id : "")}">
              <span>${esc(t("catalog.try"))}</span>
              <span aria-hidden="true">→</span>
            </button>
          </div>
        </article>
      `;
    }).join("");

    grid.querySelectorAll("[data-jump-mod]").forEach(btn => {
      btn.addEventListener("click", () => {
        if (btn.dataset.jumpEp) selectEndpoint(btn.dataset.jumpMod, btn.dataset.jumpEp);
        location.hash = "#studio";
      });
    });
  }

  /* ── API Studio ───────────────────────────────────────────────────── */

  function currentEndpoint() {
    const mods = (state.meta && state.meta.modules) || [];
    const mod = mods.find(m => m.id === state.selectedModId);
    if (!mod) return null;
    const ep = (mod.endpoints || []).find(e => e.id === state.selectedEpId);
    return ep ? { mod, ep } : null;
  }

  function selectEndpoint(modId, epId) {
    state.selectedModId = modId;
    state.selectedEpId = epId;
    state.lastResult = null;
    state.outputTab = "preview";

    const cur = currentEndpoint();
    state.paramValues = {};
    if (cur && cur.ep.params) {
      for (const p of cur.ep.params) {
        if (p.default != null) state.paramValues[p.name] = String(p.default);
      }
    }
    renderStudioSidebar();
    renderStudioStage();
  }

  function renderStudioSidebar() {
    const el = document.getElementById("studioSidebar");
    if (!el) return;
    const mods = (state.meta && state.meta.modules) || [];
    el.innerHTML = mods.map((m, idx) => {
      const mt = moduleTheme(m.id, idx);
      return `
        <div class="rail-group">
          <div class="rail-mod-title">
            <span class="share-swatch" style="background:${mt.colorVar}"></span>
            <span>${esc(loc(m.title, m.id))}</span>
          </div>
          ${(m.endpoints || []).map(ep => `
            <button type="button" class="ep-nav-btn ${state.selectedEpId === ep.id ? "active" : ""}" data-mod="${esc(m.id)}" data-ep="${esc(ep.id)}">
              <span class="ep-method-mini ${ep.method === "POST" ? "method-post" : "method-get"}">${esc(ep.method)}</span>
              <span>${esc(loc(ep.title, ep.id))}</span>
            </button>
          `).join("")}
        </div>
      `;
    }).join("");

    el.querySelectorAll(".ep-nav-btn").forEach(btn => {
      btn.addEventListener("click", () => selectEndpoint(btn.dataset.mod, btn.dataset.ep));
    });
  }

  function buildRequestSpec() {
    const cur = currentEndpoint();
    if (!cur) return null;
    const ep = cur.ep;
    const query = new URLSearchParams();
    const body = {};

    for (const p of (ep.params || [])) {
      const val = state.paramValues[p.name];
      if (val == null || String(val).trim() === "") continue;
      if (p.in === "body") body[p.name] = p.type === "number" ? Number(val) : String(val);
      else query.set(p.name, String(val));
    }

    const qs = query.toString();
    const relURL = API_PREFIX + ep.path + (qs ? "?" + qs : "");
    return { ep, method: ep.method, relURL, absURL: location.origin + relURL, body: ep.method === "POST" ? body : null };
  }

  function updateEndpointBar() {
    const spec = buildRequestSpec();
    if (!spec) return;
    const mEl = document.getElementById("studioMethod");
    const pEl = document.getElementById("studioPath");
    if (mEl) {
      mEl.textContent = spec.method;
      mEl.classList.toggle("is-post", spec.method === "POST");
    }
    if (pEl) pEl.textContent = spec.relURL;
  }

  function renderStudioStage() {
    const cur = currentEndpoint();
    const inputArea = document.getElementById("studioInputArea");
    const descEl = document.getElementById("studioDesc");
    if (!cur || !inputArea) return;

    const { ep } = cur;
    if (descEl) descEl.textContent = loc(ep.description, "");
    updateEndpointBar();

    if (ep.preview === "translate") {
      renderTranslatorInputs(inputArea, ep);
    } else if (!ep.params || !ep.params.length) {
      inputArea.innerHTML = `<p class="muted" style="margin:0;font-size:13px">${esc(t("studio.noParams"))}</p>`;
    } else {
      inputArea.innerHTML = `<div class="param-grid">${ep.params.map(renderParamField).join("")}</div>`;
      inputArea.querySelectorAll("[data-param]").forEach(ctrl => {
        const handler = () => {
          state.paramValues[ctrl.dataset.param] = ctrl.value;
          updateEndpointBar();
          if (state.outputTab === "curl" || state.outputTab === "fetch") renderStudioOutput();
        };
        ctrl.addEventListener("input", handler);
        ctrl.addEventListener("change", handler);
      });
    }

    renderStudioOutput();
  }

  function renderParamField(p) {
    const val = state.paramValues[p.name] != null ? state.paramValues[p.name] : "";
    const id = "param_" + p.name;
    if (p.type === "select" && Array.isArray(p.options)) {
      const opts = p.options.map(o => `<option value="${esc(o.value)}" ${String(val) === String(o.value) ? "selected" : ""}>${esc(loc(o.label, o.value))}</option>`).join("");
      return `<div class="field"><label for="${esc(id)}">${esc(loc(p.label, p.name))}</label><select id="${esc(id)}" data-param="${esc(p.name)}">${opts}</select></div>`;
    }
    if (p.type === "textarea") {
      return `<div class="field" style="grid-column:1 / -1"><label for="${esc(id)}">${esc(loc(p.label, p.name))}</label><textarea id="${esc(id)}" rows="3" data-param="${esc(p.name)}" placeholder="${esc(p.placeholder || "")}">${esc(val)}</textarea></div>`;
    }
    const inputType = p.type === "number" ? "number" : "text";
    return `<div class="field"><label for="${esc(id)}">${esc(loc(p.label, p.name))}</label><input id="${esc(id)}" type="${inputType}" data-param="${esc(p.name)}" value="${esc(val)}" placeholder="${esc(p.placeholder || "")}"></div>`;
  }

  function renderTranslatorInputs(container, ep) {
    const srcParam = (ep.params || []).find(p => p.name === "source");
    const tgtParam = (ep.params || []).find(p => p.name === "target");
    const srcVal = state.paramValues.source || "auto";
    const tgtVal = state.paramValues.target || "zh-TW";
    const textVal = state.paramValues.text || "";

    const renderOpts = (opts, selected) => (opts || []).map(o =>
      `<option value="${esc(o.value)}" ${o.value === selected ? "selected" : ""}>${esc(loc(o.label, o.value))}</option>`
    ).join("");

    const outData = state.lastResult && state.lastResult.ok && state.lastResult.json ? state.lastResult.json : null;
    const translatedText = outData && outData.translated_text ? outData.translated_text : "";
    const detected = outData && outData.detected_source ? outData.detected_source : "";
    const statusBadge = outData
      ? `<span class="badge badge-teal">${esc(t("studio.trDone"))}</span>`
      : "";

    container.innerHTML = `
      <div class="tr-controls">
        <select id="trSource" aria-label="Source language">${renderOpts(srcParam && srcParam.options, srcVal)}</select>
        <button type="button" class="tr-swap-btn" id="trSwapBtn" title="Swap languages">⇄</button>
        <select id="trTarget" aria-label="Target language">${renderOpts(tgtParam && tgtParam.options, tgtVal)}</select>
      </div>
      <div class="tr-grid">
        <div class="tr-pane">
          <textarea id="trInput" placeholder="${esc(t("studio.trPlaceholder"))}">${esc(textVal)}</textarea>
          <div class="tr-foot">
            <span class="mono" id="trCharCount">${textVal.length} / 5000</span>
            <span class="mono">Ctrl+Enter</span>
          </div>
        </div>
        <div class="tr-pane tr-pane-output">
          <div class="tr-result-body" id="trOutput">${translatedText ? esc(translatedText) : `<span class="muted" style="font-family:var(--font-sans);font-size:13.5px">${esc(t("studio.trOutputPlaceholder"))}</span>`}</div>
          <div class="tr-foot">
            <span>${detected ? `${esc(t("studio.trDetected"))}: <strong class="mono">${esc(detected)}</strong> ` : ""}${statusBadge}</span>
            ${translatedText ? `<button type="button" class="ep-chip" id="trCopyOut">${esc(t("common.copy"))}</button>` : ""}
          </div>
        </div>
      </div>
    `;

    const srcEl = document.getElementById("trSource");
    const tgtEl = document.getElementById("trTarget");
    const inEl = document.getElementById("trInput");
    const cntEl = document.getElementById("trCharCount");

    srcEl.addEventListener("change", () => { state.paramValues.source = srcEl.value; });
    tgtEl.addEventListener("change", () => { state.paramValues.target = tgtEl.value; });
    inEl.addEventListener("input", () => {
      state.paramValues.text = inEl.value;
      if (cntEl) cntEl.textContent = `${inEl.value.length} / 5000`;
    });
    inEl.addEventListener("keydown", e => {
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") { e.preventDefault(); runStudioRequest(); }
    });
    document.getElementById("trSwapBtn")?.addEventListener("click", () => {
      if (srcEl.value === "auto") return;
      const prev = srcEl.value;
      srcEl.value = tgtEl.value;
      tgtEl.value = prev;
      state.paramValues.source = srcEl.value;
      state.paramValues.target = tgtEl.value;
      if (translatedText) { state.paramValues.text = translatedText; inEl.value = translatedText; }
    });
    document.getElementById("trCopyOut")?.addEventListener("click", () => copyText(translatedText));
  }

  async function runStudioRequest() {
    const spec = buildRequestSpec();
    if (!spec) return;

    const runBtn = document.getElementById("studioRunBtn");
    if (runBtn) { runBtn.disabled = true; runBtn.textContent = t("studio.running"); }

    const started = performance.now();
    try {
      const fetchOpts = { method: spec.method, headers: {} };
      if (spec.method === "POST") {
        fetchOpts.headers["Content-Type"] = "application/json";
        fetchOpts.body = JSON.stringify(spec.body || {});
      }
      const res = await fetch(spec.relURL, fetchOpts);
      const latencyMs = Math.round(performance.now() - started);
      const ct = (res.headers.get("content-type") || "").toLowerCase();
      const reqId = res.headers.get("x-request-id") || "";

      let json = null, blobURL = null, mediaType = null;
      if (ct.includes("application/json")) {
        json = await res.json();
      } else if (ct.startsWith("image/") || ct.startsWith("audio/")) {
        blobURL = URL.createObjectURL(await res.blob());
        mediaType = ct.startsWith("image/") ? "image" : "audio";
      } else {
        json = { raw: await res.text() };
      }

      state.lastResult = { ok: res.ok, status: res.status, latencyMs, reqId, json, blobURL, mediaType, finalURL: res.url };
    } catch (err) {
      state.lastResult = { ok: false, status: 0, latencyMs: Math.round(performance.now() - started), json: { error: { code: "network_error", message: String(err) } } };
    } finally {
      if (runBtn) { runBtn.disabled = false; runBtn.textContent = t("studio.run"); }
      renderStudioStage();
      fetchStats();
    }
  }

  function renderStudioOutput() {
    const outEl = document.getElementById("studioOutput");
    const metaEl = document.getElementById("studioRespMeta");
    const spec = buildRequestSpec();
    if (!outEl || !spec) return;

    document.querySelectorAll("[data-out-tab]").forEach(btn => {
      btn.classList.toggle("active", btn.dataset.outTab === state.outputTab);
    });

    const r = state.lastResult;
    if (metaEl) {
      if (r) {
        metaEl.innerHTML = `<span class="badge ${r.ok ? "badge-ok" : "badge-down"}">HTTP ${esc(r.status || "ERR")}</span><span>${esc(r.latencyMs)} ms</span>${r.reqId ? `<span>${esc(r.reqId)}</span>` : ""}`;
      } else {
        metaEl.innerHTML = "";
      }
    }

    if (state.outputTab === "curl") {
      const cmd = spec.method === "POST"
        ? `curl -sS -X POST "${spec.absURL}" \\\n  -H "Content-Type: application/json" \\\n  -d '${JSON.stringify(spec.body || {})}'`
        : `curl -sS "${spec.absURL}"`;
      outEl.innerHTML = `<pre class="code-block">${esc(cmd)}</pre>`;
      return;
    }

    if (state.outputTab === "fetch") {
      const code = spec.method === "POST"
        ? `const res = await fetch("${spec.absURL}", {\n  method: "POST",\n  headers: { "Content-Type": "application/json" },\n  body: JSON.stringify(${JSON.stringify(spec.body || {}, null, 2)})\n});\nconst data = await res.json();`
        : `const res = await fetch("${spec.absURL}");\nconst data = await res.json();`;
      outEl.innerHTML = `<pre class="code-block">${esc(code)}</pre>`;
      return;
    }

    if (!r) {
      outEl.innerHTML = `<div class="empty-state">${esc(t("studio.empty"))}</div>`;
      return;
    }

    if (state.outputTab === "json" || !r.ok) {
      outEl.innerHTML = `<pre class="code-block">${highlightJSON(r.json || { final_url: r.finalURL })}</pre>`;
      return;
    }

    const kind = spec.ep.preview;
    if (r.blobURL && r.mediaType === "image") {
      outEl.innerHTML = `<div class="preview-image-stage"><div class="preview-frame"><img src="${r.blobURL}" alt="preview" id="studioImgPreview"></div></div>`;
      wireLightboxImage("studioImgPreview", r.blobURL);
      return;
    }
    if (r.blobURL && r.mediaType === "audio") {
      outEl.innerHTML = `<div class="preview-audio-stage"><audio controls src="${r.blobURL}"></audio></div>`;
      return;
    }

    if (kind === "image" && r.json && r.json.item) {
      const it = r.json.item;
      const imgSrc = safeURL(it.url);
      outEl.innerHTML = `
        <div class="preview-image-stage">
          <div class="preview-frame">
            ${imgSrc ? `<img src="${esc(imgSrc)}" alt="${esc(it.name)}" referrerpolicy="no-referrer" id="studioImgPreview">` : ""}
          </div>
          <div class="preview-meta-row">
            <div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center">
              <span class="badge badge-neutral">${esc(it.category)}</span>
              ${it.source ? `<span class="badge badge-indigo">${esc(it.source)}</span>` : ""}
              <span class="mono muted">${fmtBytes(it.size_bytes)}</span>
            </div>
            ${imgSrc ? `<a href="${esc(imgSrc)}" target="_blank" rel="noopener" class="folio-cta">${esc(t("studio.openOriginal"))} →</a>` : ""}
          </div>
        </div>
      `;
      if (imgSrc) wireLightboxImage("studioImgPreview", imgSrc);
      return;
    }

    if (kind === "audio" && r.json && r.json.item) {
      const it = r.json.item;
      const src = safeURL(it.url);
      outEl.innerHTML = `
        <div class="preview-audio-stage">
          <div style="display:flex;justify-content:space-between;gap:12px;flex-wrap:wrap;align-items:baseline">
            <div>
              <div style="font-family:var(--font-serif);font-size:20px;font-weight:600">${esc(it.title)}</div>
              <div class="muted" style="font-size:13px">${esc(it.artist)}${it.album ? " · " + esc(it.album) : ""}</div>
            </div>
            <div style="display:flex;gap:8px;align-items:center">
              ${it.source ? `<span class="badge badge-coral">${esc(it.source)}</span>` : ""}
              ${it.duration_sec ? `<span class="mono muted">${fmtDuration(it.duration_sec)}</span>` : ""}
              <span class="mono muted">${fmtBytes(it.size_bytes)}</span>
            </div>
          </div>
          ${src ? `<audio controls preload="metadata" src="${esc(src)}"></audio>` : ""}
        </div>
      `;
      return;
    }

    if (kind === "tidbit" && r.json && r.json.item) {
      const it = r.json.item;
      outEl.innerHTML = `
        <div class="preview-tidbit-card">
          <p class="preview-tidbit-text">${esc(it.content)}</p>
          <div style="display:flex;gap:10px;align-items:center;flex-wrap:wrap;font-size:12.5px">
            <span class="badge badge-gold">${esc(it.category)}</span>
            <span class="badge badge-neutral">${esc(it.lang)}</span>
            ${it.source ? `<span class="muted">— ${esc(it.source)}</span>` : ""}
          </div>
        </div>
      `;
      return;
    }

    outEl.innerHTML = `<pre class="code-block">${highlightJSON(r.json)}</pre>`;
  }

  function wireLightboxImage(imgId, src) {
    const img = document.getElementById(imgId);
    const lb = document.getElementById("lightbox");
    const lbImg = document.getElementById("lightboxImg");
    if (!img || !lb || !lbImg) return;
    img.addEventListener("click", () => { lbImg.src = src; lb.hidden = false; });
  }

  /* ── Activity ─────────────────────────────────────────────────────── */

  function renderActivityFilters() {
    const bar = document.getElementById("activityFilters");
    if (!bar) return;
    const mods = (state.meta && state.meta.modules) || [];
    const items = [{ id: "all", label: t("activity.all"), colorVar: null }].concat(
      mods.map((m, idx) => ({ id: m.id, label: loc(m.title, m.id), colorVar: moduleTheme(m.id, idx).colorVar }))
    );
    bar.innerHTML = items.map(c =>
      `<button type="button" class="filter-tab ${state.activityFilter === c.id ? "active" : ""}" data-act-filter="${esc(c.id)}">${c.colorVar ? `<span class="share-swatch" style="background:${c.colorVar}"></span>` : ""}<span>${esc(c.label)}</span></button>`
    ).join("");
    bar.querySelectorAll("[data-act-filter]").forEach(btn => {
      btn.addEventListener("click", () => {
        state.activityFilter = btn.dataset.actFilter;
        renderActivityFilters();
        fetchRecent();
      });
    });
  }

  function renderActivity() {
    const stream = document.getElementById("activityStream");
    if (!stream) return;
    if (!state.recent.length) {
      stream.innerHTML = `<div class="sheet"><div class="empty-state">${esc(t("common.noData"))}</div></div>`;
      return;
    }
    const mods = (state.meta && state.meta.modules) || [];
    stream.innerHTML = state.recent.map((item, idx) => {
      const mt = moduleTheme(item.module, idx);
      const desc = mods.find(m => m.id === item.module);
      const modTitle = desc ? loc(desc.title, item.module) : item.module;
      const link = safeURL(item.ref_url);
      const labelHTML = link
        ? `<a href="${esc(link)}" target="_blank" rel="noopener">${esc(item.label || item.ref_url)}</a>`
        : `<span>${esc(item.label || "—")}</span>`;
      const sizeStr = fmtBytes(item.size_bytes);
      return `
        <article class="activity-card" data-gem="${esc(mt.gem)}">
          <span class="mod-medallion mod-medallion-sm" style="color:${mt.colorVar};background:${mt.softVar}">${moduleIconSVG(item.module)}</span>
          <div class="activity-body">
            <div class="activity-tags">
              <span class="badge badge-${esc(mt.gem)}">${esc(modTitle)}</span>
              ${item.category ? `<span class="badge badge-neutral">${esc(item.category)}</span>` : ""}
            </div>
            <div class="activity-label">${labelHTML}</div>
          </div>
          <div class="activity-meta mono">
            <span>${esc(fmtDateTime(item.created_at))}</span>
            ${sizeStr !== "—" ? `<span class="activity-size">${esc(sizeStr)}</span>` : ""}
          </div>
        </article>
      `;
    }).join("");
  }

  /* ── Wiring ───────────────────────────────────────────────────────── */

  function wireUI() {
    applyTheme();
    darkMQ.addEventListener("change", () => {
      if ((localStorage.getItem(THEME_KEY) || "auto") === "auto") applyTheme("auto");
    });

    document.querySelectorAll("[data-theme-mode]").forEach(btn => {
      btn.addEventListener("click", () => {
        localStorage.setItem(THEME_KEY, btn.dataset.themeMode);
        applyTheme(btn.dataset.themeMode);
      });
    });

    const langSelect = document.getElementById("langSelect");
    if (langSelect) {
      langSelect.value = state.lang;
      langSelect.addEventListener("change", () => {
        state.lang = langSelect.value;
        localStorage.setItem(LANG_KEY, state.lang);
        applyI18n();
        loadSpecimenTidbit();
      });
    }

    window.addEventListener("hashchange", syncViewFromHash);
    syncViewFromHash();

    document.getElementById("copyBaseEndpoint")?.addEventListener("click", () => copyText(location.origin + API_PREFIX));
    document.getElementById("studioCopyURL")?.addEventListener("click", () => {
      const spec = buildRequestSpec();
      if (spec) copyText(spec.absURL);
    });
    document.getElementById("studioRunBtn")?.addEventListener("click", runStudioRequest);

    document.getElementById("specimenRefreshImg")?.addEventListener("click", loadSpecimenImage);
    document.getElementById("specimenRefreshTidbit")?.addEventListener("click", loadSpecimenTidbit);
    document.getElementById("specimenImg")?.addEventListener("click", () => {
      const lb = document.getElementById("lightbox");
      const lbImg = document.getElementById("lightboxImg");
      if (state.specimenImageURL && lb && lbImg) {
        lbImg.src = state.specimenImageURL;
        lb.hidden = false;
      }
    });

    document.querySelectorAll("[data-out-tab]").forEach(btn => {
      btn.addEventListener("click", () => {
        state.outputTab = btn.dataset.outTab;
        renderStudioOutput();
      });
    });

    document.getElementById("statusRefreshBtn")?.addEventListener("click", () => { fetchHealth(); fetchStats(); });
    document.getElementById("activityRefreshBtn")?.addEventListener("click", fetchRecent);

    const lb = document.getElementById("lightbox");
    document.getElementById("lightboxClose")?.addEventListener("click", () => { lb.hidden = true; });
    lb?.addEventListener("click", e => { if (e.target === lb) lb.hidden = true; });
    document.addEventListener("keydown", e => { if (e.key === "Escape" && lb && !lb.hidden) lb.hidden = true; });
  }

  wireUI();
  applyI18n();
  bootstrap();
})();
