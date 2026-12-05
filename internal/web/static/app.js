(() => {
  'use strict';

  const state = {
    range: '7d',
    surface: '',
    model: '',
    project: '',
    tab: 'overview',
    search: '',
    rollup: true,
    openConvId: null,
    summary: null,
    conversations: [],
    tools: [],
  };

  const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
  const exactFmt = new Intl.NumberFormat();
  const dateFmt = new Intl.DateTimeFormat(undefined, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
  const timeFmt = new Intl.DateTimeFormat(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });

  // DOM refs
  const sseStatus = document.getElementById('sseStatus');
  const sseStatusText = document.getElementById('sseStatusText');
  const activeAgentsBtn = document.getElementById('activeAgentsBtn');
  const activeAgentsText = document.getElementById('activeAgentsText');
  const burnRatePill = document.getElementById('burnRatePill');

  const filterSurface = document.getElementById('filterSurface');
  const filterModel = document.getElementById('filterModel');
  const filterProject = document.getElementById('filterProject');
  const resetFiltersBtn = document.getElementById('resetFiltersBtn');

  const convSearch = document.getElementById('convSearch');
  const convRollup = document.getElementById('convRollup');
  const convCountNote = document.getElementById('convCountNote');

  const convDialog = document.getElementById('convDialog');
  const convDialogTitle = document.getElementById('convDialogTitle');
  const convDialogSubtitle = document.getElementById('convDialogSubtitle');
  const convDialogBadges = document.getElementById('convDialogBadges');
  const convDialogBody = document.getElementById('convDialogBody');
  const convDialogCloseBtn = document.getElementById('convDialogCloseBtn');

  function fmtTok(n) {
    const val = Number(n) || 0;
    const abs = Math.abs(val);
    if (abs >= 1e9) return (val / 1e9).toFixed(2) + 'B';
    if (abs >= 1e6) return (val / 1e6).toFixed(2) + 'M';
    if (abs >= 1e3) return (val / 1e3).toFixed(1) + 'K';
    return String(Math.round(val));
  }

  function fmtPct(ratio) {
    const p = (Number(ratio) || 0) * 100;
    return p.toFixed(1) + '%';
  }

  function fmtTime(iso) {
    if (!iso) return '—';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime()) || d.getUTCFullYear() <= 1) return '—';
    return dateFmt.format(d);
  }

  function fmtTimeShort(iso) {
    if (!iso) return '—';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime()) || d.getUTCFullYear() <= 1) return '—';
    return timeFmt.format(d);
  }

  function esc(str) {
    return String(str ?? '')
      .replaceAll('&', '&amp;')
      .replaceAll('<', '&lt;')
      .replaceAll('>', '&gt;')
      .replaceAll('"', '&quot;')
      .replaceAll("'", '&#39;');
  }

  function buildFilterQuery(extra = {}) {
    const p = new URLSearchParams();
    p.set('range', state.range);
    if (state.surface) p.set('surface', state.surface);
    if (state.model) p.set('model', state.model);
    if (state.project) p.set('project', state.project);
    for (const [k, v] of Object.entries(extra)) {
      if (v !== undefined && v !== null && v !== '') {
        p.set(k, String(v));
      }
    }
    return p.toString();
  }

  // --- Sortable Table Engine (per modern-web-guidance sortable-table) ---
  function reorderRows(tbody, orderedRows) {
    const canMoveBefore = 'moveBefore' in Element.prototype;
    for (const row of orderedRows) {
      if (canMoveBefore) {
        tbody.moveBefore(row, null);
      } else {
        tbody.appendChild(row);
      }
    }
  }

  function sortRows(rows, colIndex, type, direction) {
    const factor = direction === 'ascending' ? 1 : -1;
    const decorated = rows.map((row, idx) => {
      const cell = row.cells[colIndex];
      const raw = cell?.dataset.value ?? cell?.textContent.trim() ?? '';
      return {
        row,
        idx,
        val: type === 'number' ? Number(raw) || 0 : String(raw),
      };
    });
    decorated.sort((a, b) => {
      const cmp = type === 'number'
        ? a.val - b.val
        : collator.compare(a.val, b.val);
      if (cmp !== 0) return factor * cmp;
      return a.idx - b.idx;
    });
    return decorated.map((d) => d.row);
  }

  function applyCurrentSort(table, statusEl, announce) {
    const sortedTh = table.tHead?.querySelector('th[aria-sort]');
    if (!sortedTh || !table.tBodies[0]) return;
    const tbody = table.tBodies[0];
    const direction = sortedTh.getAttribute('aria-sort');
    const colIndex = sortedTh.cellIndex;
    const type = sortedTh.dataset.type || 'string';
    const rows = sortRows([...tbody.rows], colIndex, type, direction);
    reorderRows(tbody, rows);
    if (announce && statusEl) {
      const label = sortedTh.querySelector('button')?.textContent.trim() || 'column';
      statusEl.textContent = `Sorted by ${label}, ${direction}, ${rows.length} rows`;
    }
  }

  function initSortableTable(tableId, statusId) {
    const table = document.getElementById(tableId);
    const statusEl = document.getElementById(statusId);
    if (!table) return;

    const handleSortButton = (button) => {
      const th = button.closest('th');
      if (!th) return;
      const direction = th.getAttribute('aria-sort') === 'ascending' ? 'descending' : 'ascending';
      for (const header of table.tHead.rows[0].cells) {
        header.removeAttribute('aria-sort');
      }
      th.setAttribute('aria-sort', direction);
      applyCurrentSort(table, statusEl, true);
    };

    table.addEventListener('command', (event) => {
      if (event.command === '--sort' && event.source) {
        handleSortButton(event.source);
      }
    });

    // Only attach click fallback in browsers without Invoker Commands support.
    if (!('commandForElement' in HTMLButtonElement.prototype)) {
      for (const button of table.tHead.querySelectorAll('button[command="--sort"]')) {
        button.addEventListener('click', () => handleSortButton(button));
      }
    }
  }

  initSortableTable('convTable', 'convTableStatus');
  initSortableTable('toolsTable', 'toolsTableStatus');

  // --- Light-dismiss dialog fallback ---
  if (!('closedBy' in HTMLDialogElement.prototype)) {
    convDialog.addEventListener('click', (event) => {
      if (event.target !== convDialog) return;
      const rect = convDialog.getBoundingClientRect();
      const inside =
        rect.top <= event.clientY &&
        event.clientY <= rect.top + rect.height &&
        rect.left <= event.clientX &&
        event.clientX <= rect.left + rect.width;
      if (!inside) {
        convDialog.close();
      }
    });
  }

  convDialogCloseBtn.addEventListener('click', () => convDialog.close());
  convDialog.addEventListener('close', () => {
    state.openConvId = null;
  });

  // --- Data Fetching ---
  async function fetchJSON(url) {
    const res = await fetch(url, { cache: 'no-store' });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json();
  }

  async function refreshAll() {
    try {
      const summaryPromise = fetchJSON(`/api/summary?${buildFilterQuery()}`);
      const convPromise = fetchJSON(
        `/api/conversations?${buildFilterQuery({ rollup: state.rollup, q: state.search })}`
      );
      const toolsPromise = fetchJSON(`/api/tools?${buildFilterQuery()}`);

      const [summary, convs, tools] = await Promise.all([summaryPromise, convPromise, toolsPromise]);
      state.summary = summary;
      state.conversations = convs.conversations || [];
      state.tools = tools.tools || [];

      renderHeader(summary);
      syncFilterSelects(summary.options);
      renderOverview(summary);
      renderConversations(state.conversations);
      renderTools(state.tools);
      renderLiveFeed(summary.live?.recentEvents || []);

      if (state.openConvId && convDialog.open) {
        await loadConversationDetail(state.openConvId, false);
      }
    } catch (err) {
      console.error('Refresh error:', err);
    }
  }

  function renderHeader(summary) {
    const live = summary.live || {};
    const activeCount = live.activeCount || 0;
    activeAgentsText.textContent = `${activeCount} active`;
    activeAgentsBtn.classList.toggle('is-running', activeCount > 0);
    activeAgentsBtn.disabled = activeCount === 0;
    if (activeCount > 0 && live.activeConversations?.length) {
      activeAgentsBtn.dataset.convId = live.activeConversations[0].meta.id;
    } else {
      delete activeAgentsBtn.dataset.convId;
    }

    const totalRate = Math.round(live.tokensPerMin5m || 0);
    const freshRate = Math.round(live.freshPerMin5m || 0);
    burnRatePill.textContent = `${fmtTok(totalRate)} tok/m (${fmtTok(freshRate)} fresh)`;
  }

  function syncFilterSelects(options) {
    if (!options) return;
    syncSelect(filterSurface, options.surfaces || [], state.surface, 'All surfaces');
    syncSelect(filterModel, options.models || [], state.model, 'All models');
    syncSelect(filterProject, options.projects || [], state.project, 'All projects');
  }

  function syncSelect(selectEl, items, currentValue, defaultLabel) {
    const prev = currentValue;
    const existing = [...selectEl.options].map((o) => o.value);
    const target = ['', ...items];
    if (existing.length === target.length && existing.every((v, i) => v === target[i])) {
      if (selectEl.value !== prev) selectEl.value = prev;
      return;
    }
    selectEl.innerHTML = '';
    const defOpt = document.createElement('option');
    defOpt.value = '';
    defOpt.textContent = defaultLabel;
    selectEl.appendChild(defOpt);
    for (const item of items) {
      const opt = document.createElement('option');
      opt.value = item;
      opt.textContent = item;
      selectEl.appendChild(opt);
    }
    selectEl.value = target.includes(prev) ? prev : '';
  }

  function renderOverview(summary) {
    const ft = summary.filteredTotals || {};
    const noteParts = [
      `${summary.conversations || 0} conversations`,
      `${exactFmt.format(ft.steps || 0)} model steps`,
      `${fmtTok(ft.totalTokens || 0)} tokens in range`,
    ];
    document.getElementById('filteredMetaNote').textContent = noteParts.join(' · ');

    const cardsEl = document.getElementById('rollingCards');
    cardsEl.innerHTML = (summary.rollingWindows || []).map((w) => {
      const t = w.tokens || {};
      return `
        <article class="card kpi-card">
          <div class="kpi-label">
            <span>${esc(w.label)}</span>
            <span>${exactFmt.format(t.steps || 0)} steps</span>
          </div>
          <div class="kpi-value" title="${exactFmt.format(t.totalTokens || 0)} total tokens">${fmtTok(t.totalTokens)}</div>
          <div class="kpi-subgrid">
            <div>
              <span class="kpi-sub-label">Fresh Input</span>
              <span class="kpi-sub-val c-fresh" title="${exactFmt.format(t.inputTokens || 0)}">${fmtTok(t.inputTokens)}</span>
            </div>
            <div>
              <span class="kpi-sub-label">Cache Read</span>
              <span class="kpi-sub-val c-cache" title="${exactFmt.format(t.cacheReadTokens || 0)}">${fmtTok(t.cacheReadTokens)}</span>
            </div>
            <div>
              <span class="kpi-sub-label">Output · Hit</span>
              <span class="kpi-sub-val c-out" title="${exactFmt.format(t.outputTokens || 0)} output">${fmtTok(t.outputTokens)} · ${fmtPct(t.cacheHitRate)}</span>
            </div>
          </div>
        </article>
      `;
    }).join('');

    renderTimeChart(summary.timeSeries || []);
    renderBreakdown('breakdownSurface', summary.bySurface || [], 'surface');
    renderBreakdown('breakdownModel', summary.byModel || [], 'model');
    renderBreakdown('breakdownProject', summary.byProject || [], 'project');
  }

  function renderTimeChart(series) {
    const wrap = document.getElementById('timeChartWrap');
    if (!series.length) {
      wrap.innerHTML = '<div class="empty-state">No token activity in the selected window/filters.</div>';
      return;
    }

    const width = 960;
    const height = 220;
    const padL = 52;
    const padR = 16;
    const padT = 14;
    const padB = 34;
    const plotW = width - padL - padR;
    const plotH = height - padT - padB;

    const maxTotal = Math.max(
      1,
      ...series.map((b) => (b.inputTokens || 0) + (b.cacheReadTokens || 0) + (b.outputTokens || 0))
    );

    const stepW = plotW / series.length;
    const barW = Math.max(4, Math.min(28, stepW * 0.68));

    const yTicks = [0, 0.5, 1].map((frac) => {
      const y = padT + plotH * (1 - frac);
      const val = maxTotal * frac;
      return `
        <line x1="${padL}" y1="${y.toFixed(1)}" x2="${width - padR}" y2="${y.toFixed(1)}" stroke="currentColor" stroke-opacity="0.12" />
        <text x="${padL - 8}" y="${(y + 4).toFixed(1)}" text-anchor="end" font-size="10.5" fill="currentColor" fill-opacity="0.65">${fmtTok(val)}</text>
      `;
    }).join('');

    const labelEvery = Math.max(1, Math.ceil(series.length / 8));
    const bars = series.map((b, i) => {
      const x = padL + i * stepW + (stepW - barW) / 2;
      const total = (b.inputTokens || 0) + (b.cacheReadTokens || 0) + (b.outputTokens || 0);
      const hOut = ((b.outputTokens || 0) / maxTotal) * plotH;
      const hFresh = ((b.inputTokens || 0) / maxTotal) * plotH;
      const hCache = ((b.cacheReadTokens || 0) / maxTotal) * plotH;

      const yCache = padT + plotH - hCache;
      const yFresh = yCache - hFresh;
      const yOut = yFresh - hOut;

      const tip = `${b.label}: ${exactFmt.format(total)} total (${exactFmt.format(b.inputTokens)} fresh, ${exactFmt.format(b.cacheReadTokens)} cache, ${exactFmt.format(b.outputTokens)} out, ${b.steps} steps)`;
      const xLabel = (i % labelEvery === 0 || i === series.length - 1)
        ? `<text x="${(x + barW / 2).toFixed(1)}" y="${height - 10}" text-anchor="middle" font-size="10.5" fill="currentColor" fill-opacity="0.65">${esc(b.label)}</text>`
        : '';

      return `
        <g>
          <title>${esc(tip)}</title>
          <rect x="${x.toFixed(1)}" y="${yCache.toFixed(1)}" width="${barW.toFixed(1)}" height="${hCache.toFixed(1)}" fill="var(--cache)" rx="1" />
          <rect x="${x.toFixed(1)}" y="${yFresh.toFixed(1)}" width="${barW.toFixed(1)}" height="${hFresh.toFixed(1)}" fill="var(--fresh)" />
          <rect x="${x.toFixed(1)}" y="${yOut.toFixed(1)}" width="${barW.toFixed(1)}" height="${hOut.toFixed(1)}" fill="var(--output)" rx="1" />
          ${xLabel}
        </g>
      `;
    }).join('');

    wrap.innerHTML = `
      <svg class="chart-svg" viewBox="0 0 ${width} ${height}" role="img" aria-label="Token usage stacked bar chart">
        ${yTicks}
        ${bars}
      </svg>
    `;
  }

  function renderBreakdown(elId, items, filterKey) {
    const el = document.getElementById(elId);
    if (!items.length) {
      el.innerHTML = '<div class="empty-state">No data for current filter.</div>';
      return;
    }
    const maxTok = Math.max(1, ...items.map((i) => i.tokens?.totalTokens || 0));
    el.innerHTML = items.slice(0, 12).map((item) => {
      const t = item.tokens || {};
      const total = t.totalTokens || 0;
      const wTotal = (total / maxTok) * 100;
      const wFresh = total > 0 ? (t.inputTokens / total) * wTotal : 0;
      const wCache = total > 0 ? (t.cacheReadTokens / total) * wTotal : 0;
      const wOut = total > 0 ? (t.outputTokens / total) * wTotal : 0;

      return `
        <div class="breakdown-item" role="button" tabindex="0" data-filter-key="${esc(filterKey)}" data-filter-val="${esc(item.key)}" title="Click to filter by ${esc(item.label)}">
          <div class="breakdown-row">
            <span class="breakdown-name">${esc(item.label)}</span>
            <span class="breakdown-meta">${fmtTok(total)} · ${fmtPct(item.share)} · ${item.conversations} convs</span>
          </div>
          <div class="bar-track">
            <span class="bar-seg-fresh" style="width:${wFresh.toFixed(2)}%"></span>
            <span class="bar-seg-cache" style="width:${wCache.toFixed(2)}%"></span>
            <span class="bar-seg-out" style="width:${wOut.toFixed(2)}%"></span>
          </div>
        </div>
      `;
    }).join('');

    for (const row of el.querySelectorAll('.breakdown-item')) {
      const activate = () => {
        const k = row.dataset.filterKey;
        const v = row.dataset.filterVal;
        state[k] = state[k] === v ? '' : v;
        if (k === 'surface') filterSurface.value = state.surface;
        if (k === 'model') filterModel.value = state.model;
        if (k === 'project') filterProject.value = state.project;
        refreshAll();
      };
      row.addEventListener('click', activate);
      row.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          activate();
        }
      });
    }
  }

  function renderConversations(list) {
    const tbody = document.getElementById('convTableBody');
    const table = document.getElementById('convTable');
    const statusEl = document.getElementById('convTableStatus');
    convCountNote.textContent = `${list.length} conversation${list.length === 1 ? '' : 's'}`;

    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="9" class="empty-state">No conversations match your current filters.</td></tr>';
      return;
    }

    tbody.innerHTML = list.map((c) => {
      const m = c.meta || {};
      const r = c.rollup || {};
      const title = m.title || (m.agentName ? `Subagent: ${m.agentName}` : m.id);
      const lastEpoch = c.lastStepAt ? new Date(c.lastStepAt).getTime() || 0 : 0;

      const badges = [];
      if (m.isRunning) badges.push('<span class="badge badge-run">RUNNING</span>');
      if (m.surface) badges.push(`<span class="badge">${esc(m.surface)}</span>`);
      if (m.projectName) badges.push(`<span class="badge">${esc(m.projectName)}</span>`);
      if (c.childCount > 0) badges.push(`<span class="badge">${c.childCount} subagent${c.childCount === 1 ? '' : 's'}</span>`);
      if (m.nestingDepth > 0 && m.agentName) badges.push(`<span class="badge">subagent:${esc(m.agentName)}</span>`);
      if (c.compactions > 0) badges.push(`<span class="badge badge-warn">${c.compactions} compact</span>`);
      if (c.errors > 0) badges.push(`<span class="badge badge-err">${c.errors} err</span>`);

      return `
        <tr class="is-clickable" data-conv-id="${esc(m.id)}">
          <td class="conv-title-cell" data-value="${esc(title)}">
            <div class="conv-title">
              <span class="conv-title-text" title="${esc(title)}">${esc(title)}</span>
            </div>
            <div class="conv-sub">${badges.join('')}</div>
          </td>
          <td data-value="${esc(c.primaryModel || '—')}">${esc(c.primaryModel || '—')}</td>
          <td class="num c-fresh" data-value="${r.inputTokens || 0}" title="${exactFmt.format(r.inputTokens || 0)}">${fmtTok(r.inputTokens)}</td>
          <td class="num c-cache" data-value="${r.cacheReadTokens || 0}" title="${exactFmt.format(r.cacheReadTokens || 0)}">${fmtTok(r.cacheReadTokens)}</td>
          <td class="num c-out" data-value="${r.outputTokens || 0}" title="${exactFmt.format(r.outputTokens || 0)}">${fmtTok(r.outputTokens)}</td>
          <td class="num" data-value="${c.peakContext || 0}" title="${exactFmt.format(c.peakContext || 0)}">${fmtTok(c.peakContext)}</td>
          <td class="num" data-value="${r.cacheHitRate || 0}">${fmtPct(r.cacheHitRate)}</td>
          <td class="num" data-value="${r.steps || 0}">${exactFmt.format(r.steps || 0)}</td>
          <td class="num" data-value="${lastEpoch}">${fmtTime(c.lastStepAt)}</td>
        </tr>
      `;
    }).join('');

    for (const tr of tbody.rows) {
      tr.addEventListener('click', () => {
        const id = tr.dataset.convId;
        if (id) openConversationDetail(id);
      });
    }

    applyCurrentSort(table, statusEl, false);
  }

  function renderTools(list) {
    const tbody = document.getElementById('toolsTableBody');
    const table = document.getElementById('toolsTable');
    const statusEl = document.getElementById('toolsTableStatus');

    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="empty-state">No tool calls recorded for current filters.</td></tr>';
      return;
    }

    tbody.innerHTML = list.map((t) => {
      const topLinks = (t.topConversations || []).slice(0, 3).map((ref) => `
        <button type="button" class="tool-link" data-conv-id="${esc(ref.id)}" title="${esc(ref.title)} (${ref.calls} calls, +${exactFmt.format(ref.contextBloat)} bloat)">
          ${esc(ref.title.slice(0, 26))}${ref.title.length > 26 ? '…' : ''} (${ref.calls})
        </button>
      `).join('');

      return `
        <tr>
          <td data-value="${esc(t.name)}"><strong><code>${esc(t.name)}</code></strong></td>
          <td class="num" data-value="${t.calls || 0}">${exactFmt.format(t.calls || 0)}</td>
          <td class="num" data-value="${t.steps || 0}">${exactFmt.format(t.steps || 0)}</td>
          <td class="num c-out" data-value="${t.outputTokens || 0}" title="${exactFmt.format(t.outputTokens || 0)}">${fmtTok(t.outputTokens)}</td>
          <td class="num c-fresh" data-value="${t.contextBloat || 0}" title="${exactFmt.format(t.contextBloat || 0)}">${fmtTok(t.contextBloat)}</td>
          <td class="num" data-value="${t.avgBloatPerCall || 0}">${fmtTok(t.avgBloatPerCall)}</td>
          <td><div class="tool-pills">${topLinks || '<span class="muted">—</span>'}</div></td>
        </tr>
      `;
    }).join('');

    for (const btn of tbody.querySelectorAll('.tool-link')) {
      btn.addEventListener('click', () => openConversationDetail(btn.dataset.convId));
    }

    applyCurrentSort(table, statusEl, false);
  }

  function renderLiveFeed(events) {
    const el = document.getElementById('liveFeedList');
    if (!events.length) {
      el.innerHTML = '<div class="card empty-state">No recent steps logged yet.</div>';
      return;
    }

    el.innerHTML = events.map((ev) => {
      const tools = (ev.tools || []).map((t) => `<span class="badge">${esc(t)}</span>`).join('');
      const typeBadge = ev.type === 'CHECKPOINT'
        ? '<span class="badge badge-warn">COMPACT</span>'
        : ev.type === 'ERROR_MESSAGE'
          ? '<span class="badge badge-err">ERROR</span>'
          : '';
      return `
        <div class="live-row" data-conv-id="${esc(ev.convId)}">
          <div class="live-time">${fmtTimeShort(ev.createdAt)}</div>
          <div class="live-main">
            <div class="live-title">${esc(ev.convTitle)} <span class="muted">· step #${ev.stepIndex}</span></div>
            <div class="live-meta">
              <span class="badge">${esc(ev.surface || 'App')}</span>
              ${ev.model ? `<span class="badge">${esc(ev.model)}</span>` : ''}
              ${ev.agentName ? `<span class="badge">subagent:${esc(ev.agentName)}</span>` : ''}
              ${typeBadge}
              ${tools}
            </div>
          </div>
          <div class="live-tokens">
            <div><span class="c-fresh">+${fmtTok(ev.inputTokens)}</span> · <span class="c-cache">${fmtTok(ev.cacheReadTokens)}</span> · <span class="c-out">${fmtTok(ev.outputTokens)}</span></div>
            <div class="muted">ctx ${fmtTok(ev.contextSize)}</div>
          </div>
        </div>
      `;
    }).join('');

    for (const row of el.querySelectorAll('.live-row')) {
      row.addEventListener('click', () => openConversationDetail(row.dataset.convId));
    }
  }

  // --- Conversation Dig-Deep Dialog ---
  async function openConversationDetail(id) {
    state.openConvId = id;
    if (!convDialog.open) {
      convDialog.showModal();
    }
    await loadConversationDetail(id, true);
  }

  async function loadConversationDetail(id, showLoading) {
    if (showLoading) {
      convDialogTitle.textContent = 'Loading…';
      convDialogSubtitle.textContent = id;
      convDialogBadges.innerHTML = '';
      convDialogBody.innerHTML = '<div class="empty-state">Loading conversation telemetry…</div>';
    }
    try {
      const detail = await fetchJSON(`/api/conversations/${encodeURIComponent(id)}`);
      renderConversationDetail(detail);
    } catch (err) {
      convDialogBody.innerHTML = `<div class="empty-state">Failed to load conversation: ${esc(err.message)}</div>`;
    }
  }

  function renderConversationDetail(detail) {
    const sum = detail.summary || {};
    const m = sum.meta || {};
    const d = sum.direct || {};
    const r = sum.rollup || {};
    const steps = detail.steps || [];

    convDialogTitle.textContent = m.title || (m.agentName ? `Subagent: ${m.agentName}` : m.id);
    const ws = (m.workspaceUris && m.workspaceUris[0]) || m.projectName || '';
    convDialogSubtitle.textContent = `${m.id} · ${ws}`;

    const badges = [];
    if (m.isRunning) badges.push('<span class="badge badge-run">RUNNING</span>');
    if (m.surface) badges.push(`<span class="badge">${esc(m.surface)}</span>`);
    if (sum.primaryModel) badges.push(`<span class="badge">${esc(sum.primaryModel)}</span>`);
    if (m.agentName) badges.push(`<span class="badge">agent: ${esc(m.agentName)}</span>`);
    convDialogBadges.innerHTML = badges.join('');

    const parentHtml = detail.parent
      ? `<div><button type="button" class="chip-btn" data-open-conv="${esc(detail.parent.id)}">↑ Back to parent: ${esc(detail.parent.title || detail.parent.id)}</button></div>`
      : '';

    const childrenHtml = detail.children?.length
      ? `
        <div class="card">
          <div class="card-head"><h3>Child Subagents (${detail.children.length})</h3></div>
          <div class="subagent-chips">
            ${detail.children.map((ch) => `
              <button type="button" class="chip-btn" data-open-conv="${esc(ch.meta.id)}">
                <span>${esc(ch.meta.agentName || 'subagent')}</span>
                <span class="muted">${fmtTok(ch.direct.totalTokens)} tok · ${ch.direct.steps} steps</span>
              </button>
            `).join('')}
          </div>
        </div>
      `
      : '';

    const kpiHtml = `
      <div class="kpi-grid">
        <div class="card kpi-card">
          <div class="kpi-label"><span>Direct Tokens</span><span>${exactFmt.format(d.steps || 0)} steps</span></div>
          <div class="kpi-value">${fmtTok(d.totalTokens)}</div>
          <div class="kpi-subgrid">
            <div><span class="kpi-sub-label">Fresh</span><span class="kpi-sub-val c-fresh">${fmtTok(d.inputTokens)}</span></div>
            <div><span class="kpi-sub-label">Cache</span><span class="kpi-sub-val c-cache">${fmtTok(d.cacheReadTokens)}</span></div>
            <div><span class="kpi-sub-label">Output</span><span class="kpi-sub-val c-out">${fmtTok(d.outputTokens)}</span></div>
          </div>
        </div>
        <div class="card kpi-card">
          <div class="kpi-label"><span>Rollup (+Subagents)</span><span>${sum.childCount || 0} children</span></div>
          <div class="kpi-value">${fmtTok(r.totalTokens)}</div>
          <div class="kpi-subgrid">
            <div><span class="kpi-sub-label">Fresh</span><span class="kpi-sub-val c-fresh">${fmtTok(r.inputTokens)}</span></div>
            <div><span class="kpi-sub-label">Cache</span><span class="kpi-sub-val c-cache">${fmtTok(r.cacheReadTokens)}</span></div>
            <div><span class="kpi-sub-label">Output</span><span class="kpi-sub-val c-out">${fmtTok(r.outputTokens)}</span></div>
          </div>
        </div>
        <div class="card kpi-card">
          <div class="kpi-label"><span>Context &amp; Health</span><span>${sum.toolCalls || 0} tool calls</span></div>
          <div class="kpi-value">${fmtTok(sum.peakContext)}</div>
          <div class="kpi-subgrid">
            <div><span class="kpi-sub-label">Cache Hit</span><span class="kpi-sub-val">${fmtPct(d.cacheHitRate)}</span></div>
            <div><span class="kpi-sub-label">Compactions</span><span class="kpi-sub-val">${sum.compactions || 0}</span></div>
            <div><span class="kpi-sub-label">Errors</span><span class="kpi-sub-val">${sum.errors || 0}</span></div>
          </div>
        </div>
      </div>
    `;

    const ctxChartHtml = buildContextChart(steps);

    const toolsHtml = detail.tools?.length
      ? `
        <div class="card">
          <div class="card-head"><h3>Tools Used in This Conversation</h3></div>
          <div class="tool-pills">
            ${detail.tools.map((t) => `<span class="badge"><code>${esc(t.name)}</code> · ${t.calls} calls · +${fmtTok(t.contextBloat)} bloat</span>`).join('')}
          </div>
        </div>
      `
      : '';

    const timelineRows = [...steps].reverse().slice(0, 250).map((st) => {
      const tools = (st.tools || []).map((t) => `<span class="badge">${esc(t)}</span>`).join('');
      const note = st.errorMsg
        ? `<span class="badge badge-err">${esc(st.errorMsg)}</span>`
        : st.type === 'CHECKPOINT'
          ? '<span class="badge badge-warn">Compaction checkpoint</span>'
          : st.nextFreshDelta > 0
            ? `<span class="muted">+${fmtTok(st.nextFreshDelta)} bloat next</span>`
            : '';
      return `
        <tr>
          <td class="num">#${st.stepIndex}</td>
          <td>${esc(st.type)}</td>
          <td>${esc(st.model || '—')}</td>
          <td class="num c-fresh">${fmtTok(st.inputTokens)}</td>
          <td class="num c-cache">${fmtTok(st.cacheReadTokens)}</td>
          <td class="num c-out">${fmtTok(st.outputTokens)}</td>
          <td class="num">${fmtTok(st.contextSize)}</td>
          <td><div class="tool-pills">${tools}${note}</div></td>
          <td class="num">${fmtTimeShort(st.createdAt)}</td>
        </tr>
      `;
    }).join('');

    const timelineHtml = `
      <div class="card table-card">
        <div class="table-wrap" tabindex="0">
          <table>
            <caption class="table-caption">Step-by-step timeline (newest first, up to 250 steps shown)</caption>
            <thead>
              <tr>
                <th scope="col" class="num">Step</th>
                <th scope="col">Type</th>
                <th scope="col">Model</th>
                <th scope="col" class="num">Fresh</th>
                <th scope="col" class="num">Cache</th>
                <th scope="col" class="num">Output</th>
                <th scope="col" class="num">Context</th>
                <th scope="col">Actions / Notes</th>
                <th scope="col" class="num">Time</th>
              </tr>
            </thead>
            <tbody>${timelineRows || '<tr><td colspan="9" class="empty-state">No steps recorded.</td></tr>'}</tbody>
          </table>
        </div>
      </div>
    `;

    convDialogBody.innerHTML = parentHtml + kpiHtml + ctxChartHtml + childrenHtml + toolsHtml + timelineHtml;

    for (const btn of convDialogBody.querySelectorAll('[data-open-conv]')) {
      btn.addEventListener('click', () => openConversationDetail(btn.dataset.openConv));
    }
  }

  function buildContextChart(steps) {
    const pts = steps.filter((s) => s.contextSize > 0 || s.type === 'CHECKPOINT' || s.type === 'ERROR_MESSAGE');
    if (pts.length < 2) return '';

    const width = 920;
    const height = 165;
    const padL = 52;
    const padR = 16;
    const padT = 14;
    const padB = 24;
    const plotW = width - padL - padR;
    const plotH = height - padT - padB;
    const maxCtx = Math.max(1, ...pts.map((p) => p.contextSize || 0));

    const coords = pts.map((p, i) => {
      const x = padL + (i / (pts.length - 1)) * plotW;
      const y = padT + plotH - ((p.contextSize || 0) / maxCtx) * plotH;
      return { x, y, p };
    });

    const linePath = coords.map((c, i) => `${i === 0 ? 'M' : 'L'}${c.x.toFixed(1)},${c.y.toFixed(1)}`).join(' ');
    const areaPath = `${linePath} L${coords[coords.length - 1].x.toFixed(1)},${(padT + plotH).toFixed(1)} L${coords[0].x.toFixed(1)},${(padT + plotH).toFixed(1)} Z`;

    const markers = coords
      .filter((c) => c.p.type === 'CHECKPOINT' || c.p.type === 'ERROR_MESSAGE')
      .map((c) => {
        const col = c.p.type === 'CHECKPOINT' ? 'var(--output)' : 'var(--danger)';
        return `<circle cx="${c.x.toFixed(1)}" cy="${c.y.toFixed(1)}" r="4" fill="${col}"><title>Step #${c.p.stepIndex}: ${esc(c.p.type)}</title></circle>`;
      }).join('');

    return `
      <div class="card">
        <div class="card-head">
          <h3>Context Window Growth</h3>
          <span class="muted">Peak ${fmtTok(maxCtx)} tokens across ${pts.length} steps</span>
        </div>
        <div class="chart-wrap">
          <svg class="chart-svg" viewBox="0 0 ${width} ${height}" role="img" aria-label="Context window size over conversation steps">
            <line x1="${padL}" y1="${padT}" x2="${width - padR}" y2="${padT}" stroke="currentColor" stroke-opacity="0.12" />
            <line x1="${padL}" y1="${padT + plotH}" x2="${width - padR}" y2="${padT + plotH}" stroke="currentColor" stroke-opacity="0.15" />
            <text x="${padL - 8}" y="${padT + 4}" text-anchor="end" font-size="10.5" fill="currentColor" fill-opacity="0.65">${fmtTok(maxCtx)}</text>
            <text x="${padL - 8}" y="${padT + plotH + 4}" text-anchor="end" font-size="10.5" fill="currentColor" fill-opacity="0.65">0</text>
            <path d="${areaPath}" fill="var(--brand)" fill-opacity="0.14" />
            <path d="${linePath}" fill="none" stroke="var(--brand)" stroke-width="2" />
            ${markers}
          </svg>
        </div>
      </div>
    `;
  }

  // --- Event Wiring ---
  for (const btn of document.querySelectorAll('.range-btn')) {
    btn.addEventListener('click', () => {
      state.range = btn.dataset.range;
      for (const b of document.querySelectorAll('.range-btn')) {
        b.classList.toggle('is-active', b === btn);
      }
      refreshAll();
    });
  }

  for (const tabBtn of document.querySelectorAll('.tab-btn')) {
    tabBtn.addEventListener('click', () => {
      const targetId = tabBtn.getAttribute('aria-controls');
      for (const b of document.querySelectorAll('.tab-btn')) {
        const active = b === tabBtn;
        b.classList.toggle('is-active', active);
        b.setAttribute('aria-selected', String(active));
      }
      for (const panel of document.querySelectorAll('.tab-panel')) {
        panel.hidden = panel.id !== targetId;
      }
    });
  }

  filterSurface.addEventListener('change', () => {
    state.surface = filterSurface.value;
    refreshAll();
  });
  filterModel.addEventListener('change', () => {
    state.model = filterModel.value;
    refreshAll();
  });
  filterProject.addEventListener('change', () => {
    state.project = filterProject.value;
    refreshAll();
  });

  resetFiltersBtn.addEventListener('click', () => {
    state.surface = '';
    state.model = '';
    state.project = '';
    state.search = '';
    filterSurface.value = '';
    filterModel.value = '';
    filterProject.value = '';
    convSearch.value = '';
    refreshAll();
  });

  let searchTimer = null;
  convSearch.addEventListener('input', () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
      state.search = convSearch.value;
      refreshAll();
    }, 150);
  });

  convRollup.addEventListener('change', () => {
    state.rollup = convRollup.checked;
    refreshAll();
  });

  activeAgentsBtn.addEventListener('click', () => {
    const id = activeAgentsBtn.dataset.convId;
    if (id) openConversationDetail(id);
  });

  // --- Live SSE ---
  let refreshTimer = null;
  function scheduleRefresh() {
    clearTimeout(refreshTimer);
    refreshTimer = setTimeout(refreshAll, 250);
  }

  function connectSSE() {
    const es = new EventSource('/api/events');
    es.addEventListener('open', () => {
      sseStatus.classList.add('is-connected');
      sseStatus.classList.remove('is-error');
      sseStatusText.textContent = 'Live';
    });
    es.addEventListener('update', () => {
      sseStatus.classList.add('is-connected');
      sseStatus.classList.remove('is-error');
      sseStatusText.textContent = 'Live';
      scheduleRefresh();
    });
    es.addEventListener('error', () => {
      sseStatus.classList.remove('is-connected');
      sseStatus.classList.add('is-error');
      sseStatusText.textContent = 'Reconnecting…';
    });
  }

  refreshAll();
  connectSSE();
})();
