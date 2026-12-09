/* ==========================================================================
   hoshi-api — Data-Driven Frontend Runtime
   100% driven by /api/v1/meta, /api/v1/health, /api/v1/stats, /api/v1/recent
   ========================================================================== */
(function () {
  "use strict";

  const API_PREFIX = (window.__HOSHI_API_PREFIX__ || "/api/v1").replace(/\/+$/, "");
  const THEME_KEY = "hoshi-api-theme";
  const LANG_KEY = "hoshi-api-lang";
  const DICT = window.HOSHI_I18N || {};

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
    return mapObj[state.lang] || mapObj["en"] || mapObj["zh-TW"] || Object.values(mapObj)[0] || fallback || "";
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
    let idx = 0;
    let val = n;
    while (val >= 1024 && idx < units.length - 1) {
      val /= 1024;
      idx++;
    }
    return (idx === 0 ? val.toFixed(0) : val.toFixed(1)) + " " + units[idx];
  }

  function fmtDuration(sec) {
    const s = Number(sec) || 0;
    if (s <= 0) return "";
    const m = Math.floor(s / 60);
    const r = s % 60;
    return m + ":" + String(r).padStart(2, "0");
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
        if (str) {
          return colon ? `<span class="json-key">${str}</span>${colon}` : `<span class="json-str">${str}</span>`;
        }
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
    const sel = document.getElementById("langSelect");
    if (sel) sel.value = state.lang;
    renderAll();
  }

  /* ── Routing ──────────────────────────────────────────────────────── */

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
    if (next === "overview") {
      fetchStats();
      fetchHealth();
    }
    if (next === "activity") fetchRecent();
    if (next === "status") fetchHealth();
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

  async function bootstrap() {
    const baseEl = document.getElementById("heroBaseURL");
    if (baseEl) baseEl.textContent = location.origin + API_PREFIX;

    await Promise.allSettled([fetchMeta(), fetchHealth(), fetchStats(), fetchRecent()]);
    renderAll();
  }

  /* ── Render: Overview ─────────────────────────────────────────────── */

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
    const cls = st === "ok" || st === "healthy" ? "badge-ok"
      : st === "degraded" ? "badge-degraded"
      : st === "local" ? "badge-neutral"
      : "badge-down";
    const label = t("state." + st);
    return `<span class="badge ${cls}"><span class="dot dot-${st === "healthy" ? "ok" : st === "local" ? "ok" : st}"></span>${esc(label)}</span>`;
  }

  function renderTelemetryAndStatus() {
    const ver = (state.meta && state.meta.version) || "dev";
    const navVer = document.getElementById("navVersion");
    const footVer = document.getElementById("footerVersion");
    if (navVer) navVer.textContent = ver;
    if (footVer) footVer.textContent = ver;

    const h = state.health;
    const heroSt = document.getElementById("heroStatus");
    const heroCluster = document.getElementById("heroCluster");
    const heroUpd = document.getElementById("heroUpdatedAt");
    const kpiModules = document.getElementById("kpiModules");
    const kpiHealth = document.getElementById("kpiHealth");

    const mods = (state.meta && state.meta.modules) || [];
    if (kpiModules) kpiModules.textContent = fmtNum(mods.length);

    if (!h) return;

    const overall = h.status || "ok";
    if (heroSt) {
      heroSt.innerHTML = `<span class="dot dot-${esc(overall)}"></span><span>${esc(t("state." + overall))}</span>`;
    }
    const cl = h.cluster || { mode: "standalone", nodes_online: 1, nodes_total: 1, sync_status: "local" };
    if (heroCluster) {
      heroCluster.textContent = `${cl.mode} · ${cl.nodes_online}/${cl.nodes_total} nodes`;
    }
    if (heroUpd) {
      heroUpd.textContent = fmtTime(h.timestamp);
    }

    const modHealth = h.modules || {};
    const modEntries = Object.entries(modHealth);
    const healthyMods = modEntries.filter(([, v]) => v && v.status === "ok").length;
    if (kpiHealth) {
      kpiHealth.textContent = `${healthyMods} / ${modEntries.length}`;
    }

    // Status view banner
    const banner = document.getElementById("statusBanner");
    if (banner) {
      banner.innerHTML = `
        <div class="status-stat">
          <span class="status-stat-label">${esc(t("status.overall"))}</span>
          <span class="status-stat-val">${statusBadgeHTML(overall)}</span>
        </div>
        <div class="status-stat">
          <span class="status-stat-label">${esc(t("status.mode"))}</span>
          <span class="status-stat-val mono">${esc(cl.mode)}</span>
        </div>
        <div class="status-stat">
          <span class="status-stat-label">${esc(t("status.nodes"))}</span>
          <span class="status-stat-val mono">${esc(cl.nodes_online)} / ${esc(cl.nodes_total)}</span>
        </div>
        <div class="status-stat">
          <span class="status-stat-label">${esc(t("status.sync"))}</span>
          <span class="status-stat-val">${statusBadgeHTML(cl.sync_status || "local")}</span>
        </div>
      `;
    }

    // Status view module list
    const listEl = document.getElementById("statusModuleList");
    if (listEl) {
      if (!modEntries.length) {
        listEl.innerHTML = `<p class="muted">${esc(t("common.noData"))}</p>`;
      } else {
        listEl.innerHTML = modEntries.map(([id, rep]) => {
          const desc = mods.find(m => m.id === id);
          const title = desc ? loc(desc.title, id) : id;
          const details = rep.details || {};
          const metaParts = [];
          if (details.catalog_items != null) metaParts.push(`${fmtNum(details.catalog_items)} items`);
          if (details.total_items != null) metaParts.push(`${fmtNum(details.total_items)} items`);
          if (details.outbound) {
            const ob = details.outbound;
            metaParts.push(`proxies ${ob.healthy_proxies}/${ob.configured_proxies}`);
            if (ob.fallback_direct) metaParts.push("direct fallback");
          }
          if (details.cache_entries != null) metaParts.push(`cache ${fmtNum(details.cache_entries)}`);
          return `
            <div class="health-item">
              <div>
                <div class="health-item-name">${esc(title)} <span class="mono muted" style="font-size:12px;font-weight:400">${esc(id)}</span></div>
                <div class="health-item-sub mono">${esc(metaParts.join(" · ") || rep.summary || "")}</div>
              </div>
              <div>${statusBadgeHTML(rep.status)}</div>
            </div>
          `;
        }).join("");
      }
    }

    // Status view media sources table
    const srcBody = document.getElementById("statusSourcesBody");
    if (srcBody) {
      const rows = [];
      for (const [id, rep] of modEntries) {
        const srcs = rep && rep.details && Array.isArray(rep.details.sources) ? rep.details.sources : [];
        for (const s of srcs) {
          const modeCls = s.type === "local" ? "badge-gold" : s.type === "hybrid" ? "badge-accent" : "badge-neutral";
          rows.push(`
            <tr>
              <td class="mono">${esc(id)}</td>
              <td class="mono" style="color:var(--ink);font-weight:500">${esc(s.name)}</td>
              <td><span class="badge ${modeCls}">${esc(s.type)}</span></td>
              <td class="mono">${fmtNum(s.local_count)} / ${fmtNum(s.item_count)}</td>
              <td class="mono">${esc(s.weight)}</td>
              <td>${statusBadgeHTML(s.healthy ? "ok" : "degraded")}</td>
            </tr>
          `);
        }
      }
      srcBody.innerHTML = rows.length
        ? rows.join("")
        : `<tr><td colspan="6" class="muted" style="text-align:center;padding:24px">${esc(t("common.noData"))}</td></tr>`;
    }
  }

  function renderStats() {
    const st = state.stats;
    if (!st) return;

    const kpiTotal = document.getElementById("kpiTotal");
    const kpiToday = document.getElementById("kpiToday");
    if (kpiTotal) kpiTotal.textContent = fmtNum(st.total_calls);
    if (kpiToday) kpiToday.textContent = fmtNum(st.today_calls);

    renderTrendChart(st.daily_trend || []);
    renderModuleShares(st.global || {}, st.total_calls || 0);
    renderCatalog();
  }

  function renderTrendChart(days) {
    const wrap = document.getElementById("trendChart");
    const peakEl = document.getElementById("trendPeak");
    if (!wrap) return;
    if (!days.length) {
      wrap.innerHTML = `<div class="empty-state">${esc(t("common.noData"))}</div>`;
      return;
    }

    const maxVal = Math.max(1, ...days.map(d => d.total || 0));
    if (peakEl) peakEl.textContent = `${t("trend.peak")} ${fmtNum(maxVal)}`;

    const w = 620;
    const h = 172;
    const padL = 8, padR = 8, padT = 16, padB = 26;
    const innerW = w - padL - padR;
    const innerH = h - padT - padB;
    const slotW = innerW / days.length;
    const barW = Math.max(10, Math.min(28, slotW * 0.56));

    const bars = days.map((pt, idx) => {
      const val = pt.total || 0;
      const bh = val > 0 ? Math.max(4, (val / maxVal) * innerH) : 3;
      const x = padL + idx * slotW + (slotW - barW) / 2;
      const y = padT + innerH - bh;
      const label = (pt.day || "").slice(5);
      const showLabel = idx === 0 || idx === days.length - 1 || idx % 3 === 0;
      return `
        <g>
          <rect class="${val > 0 ? "chart-bar" : "chart-bar-zero"}" x="${x.toFixed(1)}" y="${y.toFixed(1)}" width="${barW.toFixed(1)}" height="${bh.toFixed(1)}" rx="3">
            <title>${esc(pt.day)}: ${fmtNum(val)}</title>
          </rect>
          ${showLabel ? `<text class="chart-axis-text" x="${(x + barW / 2).toFixed(1)}" y="${h - 6}" text-anchor="middle">${esc(label)}</text>` : ""}
        </g>
      `;
    }).join("");

    wrap.innerHTML = `
      <svg class="chart-svg" viewBox="0 0 ${w} ${h}" role="img" aria-label="14 day call trend">
        <line x1="${padL}" y1="${padT + innerH}" x2="${w - padR}" y2="${padT + innerH}" stroke="var(--line-strong)" stroke-width="1"/>
        ${bars}
      </svg>
    `;
  }

  function renderModuleShares(globalMap, total) {
    const el = document.getElementById("moduleShareList");
    if (!el) return;
    const mods = (state.meta && state.meta.modules) || [];
    const entries = mods.map(m => ({
      id: m.id,
      title: loc(m.title, m.id),
      count: Number(globalMap[m.id] || 0),
    })).sort((a, b) => b.count - a.count);

    if (!entries.length) {
      el.innerHTML = `<p class="muted">${esc(t("common.noData"))}</p>`;
      return;
    }

    el.innerHTML = entries.map(e => {
      const pct = total > 0 ? Math.round((e.count / total) * 100) : 0;
      return `
        <div class="share-item">
          <div class="share-item-head">
            <span>${esc(e.title)}</span>
            <span class="mono muted">${fmtNum(e.count)} (${pct}%)</span>
          </div>
          <div class="share-track"><div class="share-fill" style="width:${pct}%"></div></div>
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

    grid.innerHTML = mods.map(m => {
      const primaryEp = (m.endpoints && m.endpoints[0]) || { method: "GET", path: m.mount_prefix };
      const calls = globalStats[m.id] || 0;
      return `
        <article class="mod-card">
          <div>
            <div class="mod-top">
              <span class="mod-cat">${esc(m.category)}</span>
              <span class="mono muted" style="font-size:11.5px">v${esc(m.version)}</span>
            </div>
            <h3 class="mod-title">${esc(loc(m.title, m.id))}</h3>
            <p class="mod-summary">${esc(loc(m.summary, ""))}</p>
          </div>
          <div class="mod-foot">
            <span class="mod-endpoint">${esc(primaryEp.method)} ${esc(API_PREFIX + primaryEp.path)}</span>
            <button type="button" class="mod-cta" data-open-mod="${esc(m.id)}">
              <span>${esc(t("catalog.try"))}</span>
              <span aria-hidden="true">→</span>
            </button>
          </div>
          <div class="mono muted" style="font-size:11.5px;margin-top:-10px">${esc(t("catalog.calls"))}: ${fmtNum(calls)}</div>
        </article>
      `;
    }).join("");

    grid.querySelectorAll("[data-open-mod]").forEach(btn => {
      btn.addEventListener("click", () => {
        const mod = mods.find(x => x.id === btn.dataset.openMod);
        if (mod && mod.endpoints && mod.endpoints.length > 0) {
          selectEndpoint(mod.id, mod.endpoints[0].id);
        }
        location.hash = "#studio";
      });
    });
  }

  /* ── Render: API Studio ───────────────────────────────────────────── */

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
    el.innerHTML = mods.map(m => `
      <div class="sidebar-group">
        <div class="sidebar-mod-label">${esc(loc(m.title, m.id))}</div>
        ${(m.endpoints || []).map(ep => `
          <button type="button" class="ep-nav-btn ${state.selectedEpId === ep.id ? "active" : ""}" data-mod="${esc(m.id)}" data-ep="${esc(ep.id)}">
            <span class="ep-method-mini">${esc(ep.method)}</span>
            <span>${esc(loc(ep.title, ep.id))}</span>
          </button>
        `).join("")}
      </div>
    `).join("");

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
      if (p.in === "body") {
        body[p.name] = p.type === "number" ? Number(val) : String(val);
      } else {
        query.set(p.name, String(val));
      }
    }

    const qs = query.toString();
    const relURL = API_PREFIX + ep.path + (qs ? "?" + qs : "");
    const absURL = location.origin + relURL;
    return { ep, method: ep.method, relURL, absURL, body: ep.method === "POST" ? body : null };
  }

  function updateEndpointBar() {
    const spec = buildRequestSpec();
    if (!spec) return;
    const mEl = document.getElementById("studioMethod");
    const pEl = document.getElementById("studioPath");
    if (mEl) mEl.textContent = spec.method;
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
      inputArea.innerHTML = `<div class="param-grid">${ep.params.map(p => renderParamField(p)).join("")}</div>`;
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
    const cachedBadge = outData
      ? `<span class="badge ${outData.cached ? "badge-ok" : "badge-accent"}">${esc(outData.cached ? t("studio.trCached") : t("studio.trLive"))}</span>`
      : "";

    container.innerHTML = `
      <div class="tr-controls">
        <select id="trSource" aria-label="Source language">${renderOpts(srcParam && srcParam.options, srcVal)}</select>
        <button type="button" class="tr-swap-btn" id="trSwapBtn" title="Swap languages">⇄</button>
        <select id="trTarget" aria-label="Target language">${renderOpts(tgtParam && tgtParam.options, tgtVal)}</select>
      </div>
      <div class="tr-grid">
        <div class="tr-box">
          <textarea id="trInput" placeholder="${esc(t("studio.trPlaceholder"))}">${esc(textVal)}</textarea>
          <div class="tr-box-foot">
            <span class="mono" id="trCharCount">${textVal.length} / 5000</span>
            <span>Ctrl+Enter</span>
          </div>
        </div>
        <div class="tr-box">
          <div class="tr-result-body" id="trOutput">${translatedText ? esc(translatedText) : `<span class="muted">${esc(t("studio.trOutputPlaceholder"))}</span>`}</div>
          <div class="tr-box-foot">
            <span>${detected ? `${esc(t("studio.trDetected"))}: <strong class="mono">${esc(detected)}</strong> ` : ""}${cachedBadge}</span>
            ${translatedText ? `<button type="button" class="copy-inline" id="trCopyOut">${esc(t("common.copy"))}</button>` : ""}
          </div>
        </div>
      </div>
    `;

    const srcEl = document.getElementById("trSource");
    const tgtEl = document.getElementById("trTarget");
    const inEl = document.getElementById("trInput");
    const cntEl = document.getElementById("trCharCount");
    const swapBtn = document.getElementById("trSwapBtn");
    const copyOut = document.getElementById("trCopyOut");

    srcEl.addEventListener("change", () => { state.paramValues.source = srcEl.value; });
    tgtEl.addEventListener("change", () => { state.paramValues.target = tgtEl.value; });
    inEl.addEventListener("input", () => {
      state.paramValues.text = inEl.value;
      if (cntEl) cntEl.textContent = `${inEl.value.length} / 5000`;
    });
    inEl.addEventListener("keydown", e => {
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
        e.preventDefault();
        runStudioRequest();
      }
    });
    swapBtn.addEventListener("click", () => {
      if (srcEl.value === "auto") return;
      const prevSrc = srcEl.value;
      srcEl.value = tgtEl.value;
      tgtEl.value = prevSrc;
      state.paramValues.source = srcEl.value;
      state.paramValues.target = tgtEl.value;
      if (translatedText) {
        state.paramValues.text = translatedText;
        inEl.value = translatedText;
      }
    });
    if (copyOut) {
      copyOut.addEventListener("click", () => copyText(translatedText));
    }
  }

  async function runStudioRequest() {
    const spec = buildRequestSpec();
    if (!spec) return;

    const runBtn = document.getElementById("studioRunBtn");
    if (runBtn) {
      runBtn.disabled = true;
      runBtn.textContent = t("studio.running");
    }

    const started = performance.now();
    try {
      const fetchOpts = { method: spec.method, headers: {} };
      let fetchURL = spec.relURL;
      if (spec.method === "POST") {
        fetchOpts.headers["Content-Type"] = "application/json";
        fetchOpts.body = JSON.stringify(spec.body || {});
      }

      // If user chose redirect/stream on image/music, let's fetch directly or inspect response type cleanly.
      const res = await fetch(fetchURL, fetchOpts);
      const latencyMs = Math.round(performance.now() - started);
      const ct = (res.headers.get("content-type") || "").toLowerCase();
      const reqId = res.headers.get("x-request-id") || "";

      let json = null;
      let blobURL = null;
      let mediaType = null;

      if (ct.includes("application/json")) {
        json = await res.json();
      } else if (ct.startsWith("image/") || ct.startsWith("audio/")) {
        const blob = await res.blob();
        blobURL = URL.createObjectURL(blob);
        mediaType = ct.startsWith("image/") ? "image" : "audio";
      } else {
        const txt = await res.text();
        json = { raw: txt };
      }

      state.lastResult = {
        ok: res.ok,
        status: res.status,
        latencyMs,
        reqId,
        json,
        blobURL,
        mediaType,
        finalURL: res.url,
      };
    } catch (err) {
      state.lastResult = {
        ok: false,
        status: 0,
        latencyMs: Math.round(performance.now() - started),
        json: { error: { code: "network_error", message: String(err) } },
      };
    } finally {
      if (runBtn) {
        runBtn.disabled = false;
        runBtn.textContent = t("studio.run");
      }
      renderStudioStage();
      // Refresh live stats unobtrusively after an invocation.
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
        const cls = r.ok ? "badge-ok" : "badge-down";
        metaEl.innerHTML = `<span class="badge ${cls}">HTTP ${esc(r.status || "ERR")}</span><span>${esc(r.latencyMs)} ms</span>${r.reqId ? `<span>${esc(r.reqId)}</span>` : ""}`;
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

    // Specialized rich preview mode
    const kind = spec.ep.preview;
    if (r.blobURL && r.mediaType === "image") {
      outEl.innerHTML = `
        <div class="preview-image-stage">
          <div class="preview-frame"><img src="${r.blobURL}" alt="preview" id="studioImgPreview"></div>
        </div>
      `;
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
              <span class="badge ${it.local_hit ? "badge-gold" : "badge-accent"}">${esc(it.local_hit ? t("studio.localHit") : t("studio.remoteHit"))} · ${esc(it.source)}</span>
              <span class="mono muted">${fmtBytes(it.size_bytes)}</span>
            </div>
            ${imgSrc ? `<a href="${esc(imgSrc)}" target="_blank" rel="noopener" class="mod-cta">${esc(t("studio.openOriginal"))} →</a>` : ""}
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
              <div style="font-size:16px;font-weight:700">${esc(it.title)}</div>
              <div class="muted" style="font-size:13px">${esc(it.artist)}${it.album ? " · " + esc(it.album) : ""}</div>
            </div>
            <div style="display:flex;gap:8px;align-items:center">
              <span class="badge ${it.local_hit ? "badge-gold" : "badge-accent"}">${esc(it.local_hit ? t("studio.localHit") : t("studio.remoteHit"))} · ${esc(it.source)}</span>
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

    // Default / translate / list JSON
    outEl.innerHTML = `<pre class="code-block">${highlightJSON(r.json)}</pre>`;
  }

  function wireLightboxImage(imgId, src) {
    const img = document.getElementById(imgId);
    const lb = document.getElementById("lightbox");
    const lbImg = document.getElementById("lightboxImg");
    if (!img || !lb || !lbImg) return;
    img.addEventListener("click", () => {
      lbImg.src = src;
      lb.hidden = false;
    });
  }

  /* ── Render: Activity ─────────────────────────────────────────────── */

  function renderActivityFilters() {
    const bar = document.getElementById("activityFilters");
    if (!bar) return;
    const mods = (state.meta && state.meta.modules) || [];
    const chips = [{ id: "all", label: t("activity.all") }].concat(
      mods.map(m => ({ id: m.id, label: loc(m.title, m.id) }))
    );
    bar.innerHTML = chips.map(c =>
      `<button type="button" class="chip ${state.activityFilter === c.id ? "active" : ""}" data-act-filter="${esc(c.id)}">${esc(c.label)}</button>`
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
    const body = document.getElementById("activityTableBody");
    if (!body) return;
    if (!state.recent.length) {
      body.innerHTML = `<tr><td colspan="5" class="muted" style="text-align:center;padding:28px">${esc(t("common.noData"))}</td></tr>`;
      return;
    }
    body.innerHTML = state.recent.map(item => {
      const link = safeURL(item.ref_url);
      const labelHTML = link
        ? `<a href="${esc(link)}" target="_blank" rel="noopener" style="color:var(--ink);text-decoration:underline;text-decoration-color:var(--line-strong)">${esc(item.label || item.ref_url)}</a>`
        : `<span style="color:var(--ink)">${esc(item.label || "—")}</span>`;
      return `
        <tr>
          <td class="mono" style="white-space:nowrap">${esc(fmtDateTime(item.created_at))}</td>
          <td><span class="badge badge-neutral">${esc(item.module)}</span></td>
          <td>${esc(item.category || "—")}</td>
          <td>${labelHTML}</td>
          <td class="mono" style="white-space:nowrap">${fmtBytes(item.size_bytes)}</td>
        </tr>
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
      });
    }

    window.addEventListener("hashchange", syncViewFromHash);
    syncViewFromHash();

    document.getElementById("copyBaseEndpoint")?.addEventListener("click", () => {
      copyText(location.origin + API_PREFIX);
    });
    document.getElementById("studioCopyURL")?.addEventListener("click", () => {
      const spec = buildRequestSpec();
      if (spec) copyText(spec.absURL);
    });
    document.getElementById("studioRunBtn")?.addEventListener("click", runStudioRequest);

    document.querySelectorAll("[data-out-tab]").forEach(btn => {
      btn.addEventListener("click", () => {
        state.outputTab = btn.dataset.outTab;
        renderStudioOutput();
      });
    });

    document.getElementById("statusRefreshBtn")?.addEventListener("click", () => {
      fetchHealth();
      fetchStats();
    });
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
