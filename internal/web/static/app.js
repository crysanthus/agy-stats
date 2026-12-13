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
    chartMode: 'tokens',
    openConvId: null,
    stepFilter: 'all',
    expandedSteps: new Map(),
    lastDetail: null,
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
  const ratesBtn = document.getElementById('ratesBtn');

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
  const ratesDialog = document.getElementById('ratesDialog');
  const ratesDialogSubtitle = document.getElementById('ratesDialogSubtitle');
  const ratesDialogBody = document.getElementById('ratesDialogBody');
  const ratesDialogCloseBtn = document.getElementById('ratesDialogCloseBtn');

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

  function fmtUSD(amount, prefix = '~$') {
    const val = Number(amount) || 0;
    if (val === 0) return '$0.00';
    if (val < 0.01) return prefix + val.toFixed(4);
    if (val < 1) return prefix + val.toFixed(3);
    return prefix + val.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  }

  function fmtRateUSD(amount) {
    const val = Number(amount) || 0;
    if (val === 0) return '$0.00';
    if (val < 0.1) return '$' + val.toFixed(3);
    return '$' + val.toFixed(2);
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

  function surfaceIconClass(surface) {
    return /cli/i.test(surface || '') ? 'ic-terminal' : 'ic-monitor';
  }

  function modelIconClass(model) {
    const m = String(model || '').toLowerCase();
    if (m === 'compaction') return 'ic-archive';
    if (m.includes('gemini')) return 'ic-sparkles';
    return 'ic-cpu';
  }

  function projectIconClass(project) {
    return !project || project === 'No Workspace' ? 'ic-folder-off' : 'ic-folder';
  }

  function windowIconClass(key) {
    switch (key) {
      case '5h': return 'ic-timer';
      case '24h': return 'ic-clock';
      case '7d': return 'ic-calendar';
      default: return 'ic-layers';
    }
  }

  function toolIconClass(name) {
    const n = String(name || '').toLowerCase();
    if (/run_command|command|terminal|bash|exec|manage_task/.test(n)) return 'ic-terminal';
    if (/edit_file|write_|replace_file|multi_replace/.test(n)) return 'ic-file-edit';
    if (/read_file|view_file|view_code|read_terminal/.test(n)) return 'ic-file-text';
    if (/browser|url|search_web/.test(n)) return 'ic-globe';
    if (/grep|find_|search|list_/.test(n)) return 'ic-search';
    if (/subagent|swarm|workflow|send_message/.test(n)) return 'ic-git-branch';
    if (/plan|step|focus|question|notify/.test(n)) return 'ic-list-checks';
    if (/schedule|timer/.test(n)) return 'ic-clock';
    if (/image/.test(n)) return 'ic-image';
    return 'ic-wrench';
  }

  function stepTypeIconClass(type) {
    switch (type) {
      case 'USER_INPUT': return 'ic-user';
      case 'SYSTEM_MESSAGE': return 'ic-settings';
      case 'PLANNER_RESPONSE': return 'ic-sparkles';
      case 'CHECKPOINT': return 'ic-archive';
      case 'ERROR_MESSAGE': return 'ic-alert';
      default: return 'ic-activity';
    }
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
  function wireLightDismiss(dlg) {
    if (!dlg || 'closedBy' in HTMLDialogElement.prototype) return;
    dlg.addEventListener('click', (event) => {
      if (event.target !== dlg) return;
      const rect = dlg.getBoundingClientRect();
      const inside =
        rect.top <= event.clientY &&
        event.clientY <= rect.top + rect.height &&
        rect.left <= event.clientX &&
        event.clientX <= rect.left + rect.width;
      if (!inside) {
        dlg.close();
      }
    });
  }

  wireLightDismiss(convDialog);
  wireLightDismiss(ratesDialog);

  convDialogCloseBtn.addEventListener('click', () => convDialog.close());
  ratesDialogCloseBtn.addEventListener('click', () => ratesDialog.close());
  convDialog.addEventListener('close', () => {
    state.openConvId = null;
    state.stepFilter = 'all';
    state.expandedSteps.clear();
    state.lastDetail = null;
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
    activeAgentsText.textContent = String(activeCount);
    const activeLabel = `${activeCount} active conversation${activeCount === 1 ? '' : 's'}${activeCount > 0 ? ' — Click to inspect' : ''}`;
    activeAgentsBtn.title = activeLabel;
    activeAgentsBtn.setAttribute('aria-label', activeLabel);
    activeAgentsBtn.classList.toggle('is-running', activeCount > 0);
    activeAgentsBtn.disabled = activeCount === 0;
    if (activeCount > 0 && live.activeConversations?.length) {
      activeAgentsBtn.dataset.convId = live.activeConversations[0].meta.id;
    } else {
      delete activeAgentsBtn.dataset.convId;
    }

    const totalRate = Math.round(live.tokensPerMin5m || 0);
    const freshRate = Math.round(live.freshPerMin5m || 0);
    const costPerHr = live.estCostPerHour5m || 0;
    burnRatePill.textContent = `${fmtTok(totalRate)} tok/m (${fmtTok(freshRate)} fresh) · ${fmtUSD(costPerHr)}/hr`;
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
    const ftCost = ft.cost || {};
    const noteParts = [
      `${summary.conversations || 0} conversations`,
      `${exactFmt.format(ft.steps || 0)} model steps`,
      `${fmtTok(ft.totalTokens || 0)} tokens (${fmtUSD(ftCost.totalUsd || 0)} est.)`,
    ];
    document.getElementById('filteredMetaNote').textContent = noteParts.join(' · ');

    const cardsEl = document.getElementById('rollingCards');
    cardsEl.innerHTML = (summary.rollingWindows || []).map((w) => {
      const t = w.tokens || {};
      const c = t.cost || {};
      const unpricedNote = c.unpricedSteps > 0 ? ` (${c.unpricedSteps} legacy steps unpriced)` : '';
      const costTip = `Fresh ${fmtUSD(c.inputUsd, '$')} · Cache ${fmtUSD(c.cacheReadUsd, '$')} · Output ${fmtUSD(c.outputUsd, '$')}${unpricedNote}`;
      return `
        <article class="card kpi-card">
          <div class="kpi-label">
            <span class="kpi-label-title icon-start ${windowIconClass(w.key)}">${esc(w.label)}</span>
            <span>${exactFmt.format(t.steps || 0)} steps</span>
          </div>
          <div class="kpi-value-row">
            <div class="kpi-value" title="${exactFmt.format(t.totalTokens || 0)} total tokens">${fmtTok(t.totalTokens)}</div>
            <div class="kpi-cost-group" title="${esc(costTip)}">
              <span class="kpi-cost">${fmtUSD(c.totalUsd)}</span>
              <span class="kpi-saved">saved ${fmtUSD(c.cacheSavedUsd, '$')}</span>
            </div>
          </div>
          <div class="kpi-subgrid">
            <div>
              <span class="kpi-sub-label">Fresh Input</span>
              <span class="kpi-sub-val c-fresh" title="${exactFmt.format(t.inputTokens || 0)}">${fmtTok(t.inputTokens)}</span>
            </div>
            <div>
              <span class="kpi-sub-label icon-start ic-zap">Cache Read</span>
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
    const isCost = state.chartMode === 'cost';
    const titleEl = document.getElementById('chartTitle');
    const subEl = document.getElementById('chartSubtitle');
    if (titleEl) titleEl.textContent = isCost ? 'Estimated API Cost Over Time' : 'Token Usage Over Time';
    if (subEl) {
      subEl.textContent = isCost
        ? 'Estimated USD across fresh input, cached prefix reads, and output tokens'
        : 'Fresh input, cached prefix reads, and output tokens';
    }

    if (!series.length) {
      wrap.innerHTML = '<div class="empty-state">No token activity in the selected window/filters.</div>';
      return;
    }

    const width = 960;
    const height = 220;
    const padL = 56;
    const padR = 16;
    const padT = 14;
    const padB = 34;
    const plotW = width - padL - padR;
    const plotH = height - padT - padB;

    const bucketVal = (b) => isCost
      ? (b.totalUsd || 0)
      : (b.inputTokens || 0) + (b.cacheReadTokens || 0) + (b.outputTokens || 0);
    const maxTotal = Math.max(isCost ? 0.001 : 1, ...series.map(bucketVal));

    const stepW = plotW / series.length;
    const barW = Math.max(4, Math.min(28, stepW * 0.68));

    const yTicks = [0, 0.5, 1].map((frac) => {
      const y = padT + plotH * (1 - frac);
      const val = maxTotal * frac;
      const lbl = isCost ? fmtUSD(val, '$') : fmtTok(val);
      return `
        <line x1="${padL}" y1="${y.toFixed(1)}" x2="${width - padR}" y2="${y.toFixed(1)}" stroke="currentColor" stroke-opacity="0.12" />
        <text x="${padL - 8}" y="${(y + 4).toFixed(1)}" text-anchor="end" font-size="10.5" fill="currentColor" fill-opacity="0.65">${esc(lbl)}</text>
      `;
    }).join('');

    const labelEvery = Math.max(1, Math.ceil(series.length / 8));
    const bars = series.map((b, i) => {
      const x = padL + i * stepW + (stepW - barW) / 2;
      const vOut = isCost ? (b.outputUsd || 0) : (b.outputTokens || 0);
      const vFresh = isCost ? (b.inputUsd || 0) : (b.inputTokens || 0);
      const vCache = isCost ? (b.cacheReadUsd || 0) : (b.cacheReadTokens || 0);
      const total = bucketVal(b);

      const hOut = (vOut / maxTotal) * plotH;
      const hFresh = (vFresh / maxTotal) * plotH;
      const hCache = (vCache / maxTotal) * plotH;

      const yCache = padT + plotH - hCache;
      const yFresh = yCache - hFresh;
      const yOut = yFresh - hOut;

      const tip = isCost
        ? `${b.label}: ${fmtUSD(b.totalUsd)} (${fmtUSD(b.inputUsd, '$')} fresh, ${fmtUSD(b.cacheReadUsd, '$')} cache, ${fmtUSD(b.outputUsd, '$')} out, ${b.steps} steps)`
        : `${b.label}: ${exactFmt.format(total)} total (${exactFmt.format(b.inputTokens)} fresh, ${exactFmt.format(b.cacheReadTokens)} cache, ${exactFmt.format(b.outputTokens)} out, ${b.steps} steps)`;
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
      <svg class="chart-svg" viewBox="0 0 ${width} ${height}" role="img" aria-label="${isCost ? 'Estimated cost stacked bar chart' : 'Token usage stacked bar chart'}">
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
      const c = t.cost || {};
      const total = t.totalTokens || 0;
      const wTotal = (total / maxTok) * 100;
      const wFresh = total > 0 ? (t.inputTokens / total) * wTotal : 0;
      const wCache = total > 0 ? (t.cacheReadTokens / total) * wTotal : 0;
      const wOut = total > 0 ? (t.outputTokens / total) * wTotal : 0;
      const costStr = c.totalUsd > 0 ? ` · ${fmtUSD(c.totalUsd)}` : '';
      const iconCls = filterKey === 'surface'
        ? surfaceIconClass(item.label)
        : filterKey === 'model'
          ? modelIconClass(item.label)
          : projectIconClass(item.label);

      return `
        <div class="breakdown-item" role="button" tabindex="0" data-filter-key="${esc(filterKey)}" data-filter-val="${esc(item.key)}" title="Click to filter by ${esc(item.label)}">
          <div class="breakdown-row">
            <span class="breakdown-name icon-start ${iconCls}">${esc(item.label)}</span>
            <span class="breakdown-meta">${fmtTok(total)}${costStr} · ${fmtPct(item.share)} · ${item.conversations} convs</span>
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
      tbody.innerHTML = '<tr><td colspan="10" class="empty-state">No conversations match your current filters.</td></tr>';
      return;
    }

    tbody.innerHTML = list.map((c) => {
      const m = c.meta || {};
      const r = c.rollup || {};
      const rc = r.cost || {};
      const title = m.title || (m.agentName ? `Subagent: ${m.agentName}` : m.id);
      const lastEpoch = c.lastStepAt ? new Date(c.lastStepAt).getTime() || 0 : 0;
      const costTip = `Fresh ${fmtUSD(rc.inputUsd, '$')} · Cache ${fmtUSD(rc.cacheReadUsd, '$')} · Output ${fmtUSD(rc.outputUsd, '$')} · Saved ${fmtUSD(rc.cacheSavedUsd, '$')}`;

      const badges = [];
      if (m.isRunning) badges.push('<span class="badge badge-run badge-icon icon ic-play" role="img" title="Running" aria-label="Running"></span>');
      if (m.surface) badges.push(`<span class="badge badge-icon icon ${surfaceIconClass(m.surface)}" role="img" title="${esc(m.surface)}" aria-label="${esc(m.surface)}"></span>`);
      if (m.projectName) badges.push(`<span class="badge icon-start ${projectIconClass(m.projectName)}" title="Project: ${esc(m.projectName)}">${esc(m.projectName)}</span>`);
      if (c.childCount > 0) badges.push(`<span class="badge icon-start ic-git-branch" title="${c.childCount} subagent${c.childCount === 1 ? '' : 's'}">${c.childCount}</span>`);
      if (m.nestingDepth > 0 && m.agentName) badges.push(`<span class="badge icon-start ic-bot" title="Subagent: ${esc(m.agentName)}">${esc(m.agentName)}</span>`);
      if (c.compactions > 0) badges.push(`<span class="badge badge-warn icon-start ic-archive" title="${c.compactions} compaction${c.compactions === 1 ? '' : 's'}">${c.compactions}</span>`);
      if (c.errors > 0) badges.push(`<span class="badge badge-err icon-start ic-alert" title="${c.errors} error${c.errors === 1 ? '' : 's'}">${c.errors}</span>`);

      const titleIconCls = m.isRunning ? 'ic-play' : m.nestingDepth > 0 ? 'ic-git-branch' : 'ic-message-square';
      const modelCellHtml = c.primaryModel
        ? `<span class="model-cell icon-start ${modelIconClass(c.primaryModel)}">${esc(c.primaryModel)}</span>`
        : '—';

      return `
        <tr class="is-clickable" data-conv-id="${esc(m.id)}">
          <td class="conv-title-cell" data-value="${esc(title)}">
            <div class="conv-title ${m.isRunning ? 'is-running' : ''} icon-start ${titleIconCls}">
              <span class="conv-title-text" title="${esc(title)}">${esc(title)}</span>
            </div>
            <div class="conv-sub">${badges.join('')}</div>
          </td>
          <td data-value="${esc(c.primaryModel || '—')}">${modelCellHtml}</td>
          <td class="num c-fresh" data-value="${r.inputTokens || 0}" title="${exactFmt.format(r.inputTokens || 0)}">${fmtTok(r.inputTokens)}</td>
          <td class="num c-cache" data-value="${r.cacheReadTokens || 0}" title="${exactFmt.format(r.cacheReadTokens || 0)}">${fmtTok(r.cacheReadTokens)}</td>
          <td class="num c-out" data-value="${r.outputTokens || 0}" title="${exactFmt.format(r.outputTokens || 0)}">${fmtTok(r.outputTokens)}</td>
          <td class="num c-cost" data-value="${rc.totalUsd || 0}" title="${esc(costTip)}">${rc.totalUsd > 0 ? fmtUSD(rc.totalUsd) : '—'}</td>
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
      tbody.innerHTML = '<tr><td colspan="8" class="empty-state">No tool calls recorded for current filters.</td></tr>';
      return;
    }

    tbody.innerHTML = list.map((t) => {
      const topLinks = (t.topConversations || []).slice(0, 3).map((ref) => `
        <button type="button" class="tool-link icon-start ic-message-square" data-conv-id="${esc(ref.id)}" title="${esc(ref.title)} (${ref.calls} calls, +${exactFmt.format(ref.contextBloat)} bloat, ${fmtUSD(ref.bloatCostUsd)})">
          ${esc(ref.title.slice(0, 26))}${ref.title.length > 26 ? '…' : ''} (${ref.calls})
        </button>
      `).join('');

      return `
        <tr>
          <td data-value="${esc(t.name)}"><span class="tool-name icon-start ${toolIconClass(t.name)}"><strong><code>${esc(t.name)}</code></strong></span></td>
          <td class="num" data-value="${t.calls || 0}">${exactFmt.format(t.calls || 0)}</td>
          <td class="num" data-value="${t.steps || 0}">${exactFmt.format(t.steps || 0)}</td>
          <td class="num c-out" data-value="${t.outputTokens || 0}" title="${exactFmt.format(t.outputTokens || 0)}">${fmtTok(t.outputTokens)}</td>
          <td class="num c-fresh" data-value="${t.contextBloat || 0}" title="${exactFmt.format(t.contextBloat || 0)}">${fmtTok(t.contextBloat)}</td>
          <td class="num" data-value="${t.avgBloatPerCall || 0}">${fmtTok(t.avgBloatPerCall)}</td>
          <td class="num c-cost" data-value="${t.bloatCostUsd || 0}" title="Avg ${fmtUSD(t.avgBloatCostUsd)} / call">${t.bloatCostUsd > 0 ? fmtUSD(t.bloatCostUsd) : '—'}</td>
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
      const tools = (ev.tools || []).map((t) => `<span class="badge icon-start ${toolIconClass(t)}">${esc(t)}</span>`).join('');
      const typeBadge = ev.type === 'CHECKPOINT'
        ? '<span class="badge badge-warn badge-icon icon ic-archive" role="img" title="Compaction Checkpoint" aria-label="Compaction Checkpoint"></span>'
        : ev.type === 'ERROR_MESSAGE'
          ? '<span class="badge badge-err badge-icon icon ic-alert" role="img" title="Error Message" aria-label="Error Message"></span>'
          : '';
      const surf = ev.surface || 'App';
      return `
        <div class="live-row" data-conv-id="${esc(ev.convId)}">
          <div class="live-time icon-start ic-clock">${fmtTimeShort(ev.createdAt)}</div>
          <div class="live-main">
            <div class="live-title">${esc(ev.convTitle)} <span class="muted">· step #${ev.stepIndex}</span></div>
            <div class="live-meta">
              <span class="badge badge-icon icon ${surfaceIconClass(surf)}" role="img" title="${esc(surf)}" aria-label="${esc(surf)}"></span>
              ${ev.model ? `<span class="badge icon-start ${modelIconClass(ev.model)}">${esc(ev.model)}</span>` : ''}
              ${ev.agentName ? `<span class="badge icon-start ic-bot" title="Subagent: ${esc(ev.agentName)}">${esc(ev.agentName)}</span>` : ''}
              ${typeBadge}
              ${tools}
            </div>
          </div>
          <div class="live-tokens">
            <div><span class="c-fresh">+${fmtTok(ev.inputTokens)}</span> · <span class="c-cache">${fmtTok(ev.cacheReadTokens)}</span> · <span class="c-out">${fmtTok(ev.outputTokens)}</span></div>
            <div class="muted">ctx ${fmtTok(ev.contextSize)}${ev.costUsd > 0 ? ` · <span class="c-cost">${fmtUSD(ev.costUsd)}</span>` : ''}</div>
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
    const isNewConv = state.openConvId !== id;
    state.openConvId = id;
    if (isNewConv) {
      state.stepFilter = 'all';
      state.expandedSteps.clear();
      state.lastDetail = null;
    }
    if (!convDialog.open) {
      convDialog.showModal();
    }
    await loadConversationDetail(id, isNewConv);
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
      state.lastDetail = detail;
      renderConversationDetail(detail, !showLoading);
    } catch (err) {
      convDialogBody.innerHTML = `<div class="empty-state">Failed to load conversation: ${esc(err.message)}</div>`;
    }
  }

  function matchesStepFilter(st, filter) {
    switch (filter) {
      case 'user':
        return st.type === 'USER_INPUT';
      case 'system':
        return st.type === 'SYSTEM_MESSAGE';
      case 'model':
        return st.type === 'PLANNER_RESPONSE';
      case 'events':
        return st.type === 'CHECKPOINT' || st.type === 'ERROR_MESSAGE';
      default:
        return true;
    }
  }

  function formatBytes(n) {
    const val = Number(n) || 0;
    if (val >= 1024 * 1024) return (val / (1024 * 1024)).toFixed(1) + ' MB';
    if (val >= 1024) return (val / 1024).toFixed(1) + ' KB';
    return val + ' B';
  }

  function prettyArgs(raw) {
    if (raw === undefined || raw === null) return '';
    if (typeof raw === 'string') return raw;
    try {
      return JSON.stringify(raw, null, 2);
    } catch {
      return String(raw);
    }
  }

  function stepTypeBadge(type) {
    const ic = stepTypeIconClass(type);
    switch (type) {
      case 'USER_INPUT':
        return `<span class="badge badge-user badge-icon icon ${ic}" role="img" title="USER_INPUT (User Prompt)" aria-label="USER_INPUT (User Prompt)"></span>`;
      case 'SYSTEM_MESSAGE':
        return `<span class="badge badge-sys badge-icon icon ${ic}" role="img" title="SYSTEM_MESSAGE" aria-label="SYSTEM_MESSAGE"></span>`;
      case 'PLANNER_RESPONSE':
        return `<span class="badge badge-icon icon ${ic}" role="img" title="PLANNER_RESPONSE (Model Step)" aria-label="PLANNER_RESPONSE (Model Step)"></span>`;
      case 'CHECKPOINT':
        return `<span class="badge badge-warn badge-icon icon ${ic}" role="img" title="CHECKPOINT (Compaction)" aria-label="CHECKPOINT (Compaction)"></span>`;
      case 'ERROR_MESSAGE':
        return `<span class="badge badge-err badge-icon icon ${ic}" role="img" title="ERROR_MESSAGE" aria-label="ERROR_MESSAGE"></span>`;
      default:
        return `<span class="badge badge-icon icon ${ic}" role="img" title="${esc(type)}" aria-label="${esc(type)}"></span>`;
    }
  }

  function renderStepInspectorContent(convId, stepIndex, entry) {
    if (!entry || entry.loading) {
      return '<div class="inspector-loading muted">Loading full step payload from transcript…</div>';
    }
    if (entry.error) {
      return `<div class="inspector-loading badge-err">Failed to load step #${stepIndex}: ${esc(entry.error)}</div>`;
    }
    const d = entry.data;
    const anyTrunc = Boolean(
      d.contentTruncated ||
      d.thinkingTruncated ||
      (d.toolOutputs || []).some((o) => o.truncated)
    );

    const copyItems = [];
    const registerCopy = (text) => {
      const idx = copyItems.length;
      copyItems.push(text);
      return idx;
    };

    const metaBits = [
      `<strong>Step #${d.stepIndex}</strong>`,
      stepTypeBadge(d.type),
      d.source ? `<span class="badge badge-icon icon ${surfaceIconClass(d.source)}" role="img" title="Source: ${esc(d.source)}" aria-label="Source: ${esc(d.source)}"></span>` : '',
      d.model ? `<span class="badge icon-start ${modelIconClass(d.model)}">${esc(d.model)}</span>` : '',
      d.logFile ? `<span class="badge icon-start ic-file-text">${esc(d.logFile)}</span>` : '',
      d.createdAt ? `<span class="muted">${fmtTime(d.createdAt)}</span>` : '',
    ].filter(Boolean).join(' ');

    const loadFullBtn = anyTrunc
      ? `<button type="button" class="btn-ghost btn-sm btn-icon icon ic-maximize" data-load-full="${stepIndex}" title="Load Full Untruncated" aria-label="Load Full Untruncated"></button>`
      : '';

    let bodyHtml = '';
    if (d.content) {
      const cid = registerCopy(d.content);
      const label = d.type === 'USER_INPUT'
        ? 'User Prompt'
        : d.type === 'SYSTEM_MESSAGE'
          ? 'System Message'
          : d.type === 'CHECKPOINT'
            ? 'Compaction Checkpoint Summary'
            : 'Content';
      const contentIconCls = d.type === 'USER_INPUT'
        ? 'ic-user'
        : d.type === 'SYSTEM_MESSAGE'
          ? 'ic-settings'
          : d.type === 'CHECKPOINT'
            ? 'ic-archive'
            : 'ic-file-text';
      const truncNote = d.contentTruncated
        ? ` <span class="badge badge-warn">showing 200 KB of ${formatBytes(d.contentBytes)}</span>`
        : `<span class="muted">${formatBytes(d.contentBytes)}</span>`;
      bodyHtml += `
        <div class="inspector-section">
          <div class="inspector-section-head">
            <span class="icon-start ${contentIconCls}">${label} ${truncNote}</span>
            <button type="button" class="btn-copy btn-icon icon" data-copy-idx="${cid}" title="Copy" aria-label="Copy"></button>
          </div>
          <pre class="inspector-pre">${esc(d.content)}</pre>
        </div>
      `;
    }

    if (d.error) {
      const cid = registerCopy(d.error);
      bodyHtml += `
        <div class="inspector-section">
          <div class="inspector-section-head">
            <span class="badge badge-err icon-start ic-alert">Error Payload</span>
            <button type="button" class="btn-copy btn-icon icon" data-copy-idx="${cid}" title="Copy" aria-label="Copy"></button>
          </div>
          <pre class="inspector-pre inspector-err">${esc(d.error)}</pre>
        </div>
      `;
    }

    if (d.thinking) {
      const cid = registerCopy(d.thinking);
      const truncNote = d.thinkingTruncated
        ? ` <span class="badge badge-warn">showing 200 KB of ${formatBytes(d.thinkingBytes)}</span>`
        : `<span class="muted">${formatBytes(d.thinkingBytes)}</span>`;
      bodyHtml += `
        <details class="inspector-details">
          <summary class="icon-start ic-brain">Thinking / Reasoning ${truncNote}</summary>
          <div class="inspector-section">
            <div class="inspector-section-head">
              <span class="muted">Model reasoning trace</span>
              <button type="button" class="btn-copy btn-icon icon" data-copy-idx="${cid}" title="Copy" aria-label="Copy"></button>
            </div>
            <pre class="inspector-pre">${esc(d.thinking)}</pre>
          </div>
        </details>
      `;
    }

    if (d.toolCalls?.length) {
      const callsHtml = d.toolCalls.map((tc) => {
        const argsStr = prettyArgs(tc.args);
        const cid = argsStr ? registerCopy(argsStr) : -1;
        return `
          <div class="inspector-tool-card">
            <div class="inspector-section-head">
              <code class="icon-start ${toolIconClass(tc.name)}">${esc(tc.name)}</code>
              ${cid >= 0 ? `<button type="button" class="btn-copy btn-icon icon" data-copy-idx="${cid}" title="Copy Args" aria-label="Copy Args"></button>` : ''}
            </div>
            ${argsStr ? `<pre class="inspector-pre">${esc(argsStr)}</pre>` : '<div class="muted">No arguments</div>'}
          </div>
        `;
      }).join('');
      bodyHtml += `
        <div class="inspector-section">
          <div class="inspector-section-head"><span class="icon-start ic-wrench">Tool Calls (${d.toolCalls.length})</span></div>
          <div class="inspector-tool-list">${callsHtml}</div>
        </div>
      `;
    }

    if (d.toolOutputs?.length) {
      const outsHtml = d.toolOutputs.map((out) => {
        const cid = registerCopy(out.content || '');
        const truncNote = out.truncated
          ? ` <span class="badge badge-warn">showing 200 KB of ${formatBytes(out.originalBytes)}</span>`
          : `<span class="muted">${formatBytes(out.originalBytes)}</span>`;
        return `
          <div class="inspector-tool-card">
            <div class="inspector-section-head">
              <span class="icon-start ic-terminal">Step #${out.stepIndex} (${esc(out.type)}) ${truncNote}</span>
              <button type="button" class="btn-copy btn-icon icon" data-copy-idx="${cid}" title="Copy" aria-label="Copy"></button>
            </div>
            <pre class="inspector-pre">${esc(out.content)}</pre>
          </div>
        `;
      }).join('');
      bodyHtml += `
        <details class="inspector-details">
          <summary class="icon-start ic-terminal">Tool Outputs (${d.toolOutputs.length} GENERIC step${d.toolOutputs.length === 1 ? '' : 's'})</summary>
          <div class="inspector-tool-list">${outsHtml}</div>
        </details>
      `;
    }

    if (!bodyHtml) {
      bodyHtml = '<div class="muted">No additional content, thinking, or tool payloads logged on this step.</div>';
    }

    return {
      html: `
        <div class="step-inspector-panel">
          <div class="inspector-head">
            <div class="badge-row">${metaBits}</div>
            ${loadFullBtn}
          </div>
          ${bodyHtml}
        </div>
      `,
      copyItems,
    };
  }

  function wireInspectorControls(panelEl, convId, stepIndex, copyItems) {
    for (const btn of panelEl.querySelectorAll('[data-copy-idx]')) {
      btn.addEventListener('click', async (e) => {
        e.stopPropagation();
        const text = copyItems[Number(btn.dataset.copyIdx)] ?? '';
        const origTitle = btn.getAttribute('title') || 'Copy';
        try {
          await navigator.clipboard.writeText(text);
          btn.classList.add('is-copied');
          btn.title = 'Copied';
          setTimeout(() => {
            btn.classList.remove('is-copied');
            btn.title = origTitle;
          }, 1200);
        } catch {
          btn.title = 'Copy failed';
          setTimeout(() => {
            btn.title = origTitle;
          }, 1200);
        }
      });
    }
    const fullBtn = panelEl.querySelector('[data-load-full]');
    if (fullBtn) {
      fullBtn.addEventListener('click', (e) => {
        e.stopPropagation();
        fetchAndExpandStep(convId, stepIndex, true);
      });
    }
  }

  async function fetchAndExpandStep(convId, stepIndex, full) {
    state.expandedSteps.set(stepIndex, { loading: true });
    if (state.lastDetail) {
      renderConversationDetail(state.lastDetail, true);
      const insp = convDialogBody.querySelector(`tr.step-inspector-row[data-inspector-for="${stepIndex}"]`);
      if (insp) insp.scrollIntoView({ block: 'nearest' });
    }
    try {
      const qs = full ? '?full=true' : '';
      const data = await fetchJSON(`/api/conversations/${encodeURIComponent(convId)}/steps/${stepIndex}${qs}`);
      if (state.openConvId !== convId) return;
      state.expandedSteps.set(stepIndex, { loading: false, data });
    } catch (err) {
      if (state.openConvId !== convId) return;
      state.expandedSteps.set(stepIndex, { loading: false, error: err.message });
    }
    if (state.lastDetail) {
      renderConversationDetail(state.lastDetail, true);
      const insp = convDialogBody.querySelector(`tr.step-inspector-row[data-inspector-for="${stepIndex}"]`);
      if (insp) insp.scrollIntoView({ block: 'nearest' });
    }
  }

  function renderConversationDetail(detail, preserveScroll) {
    const prevScroll = preserveScroll ? convDialogBody.scrollTop : 0;
    const sum = detail.summary || {};
    const m = sum.meta || {};
    const d = sum.direct || {};
    const r = sum.rollup || {};
    const steps = detail.steps || [];

    convDialogTitle.textContent = m.title || (m.agentName ? `Subagent: ${m.agentName}` : m.id);
    convDialogTitle.className = `icon-start ${m.isRunning ? 'ic-play' : m.nestingDepth > 0 ? 'ic-git-branch' : 'ic-message-square'}`;
    const ws = (m.workspaceUris && m.workspaceUris[0]) || m.projectName || '';
    convDialogSubtitle.textContent = `${m.id} · ${ws}`;

    const badges = [];
    if (m.isRunning) badges.push('<span class="badge badge-run badge-icon icon ic-play" role="img" title="Running" aria-label="Running"></span>');
    if (m.surface) badges.push(`<span class="badge badge-icon icon ${surfaceIconClass(m.surface)}" role="img" title="${esc(m.surface)}" aria-label="${esc(m.surface)}"></span>`);
    if (sum.primaryModel) badges.push(`<span class="badge icon-start ${modelIconClass(sum.primaryModel)}">${esc(sum.primaryModel)}</span>`);
    if (m.agentName) badges.push(`<span class="badge icon-start ic-bot" title="Agent: ${esc(m.agentName)}">${esc(m.agentName)}</span>`);
    convDialogBadges.innerHTML = badges.join('');

    const parentTitle = detail.parent ? (detail.parent.title || detail.parent.id) : '';
    const parentHtml = detail.parent
      ? `<div><button type="button" class="chip-btn icon-start ic-arrow-up" data-open-conv="${esc(detail.parent.id)}" title="Back to parent: ${esc(parentTitle)}" aria-label="Back to parent: ${esc(parentTitle)}">${esc(parentTitle)}</button></div>`
      : '';

    const childrenHtml = detail.children?.length
      ? `
        <div class="card">
          <div class="card-head"><h3 class="icon-start ic-git-branch">Child Subagents (${detail.children.length})</h3></div>
          <div class="subagent-chips">
            ${detail.children.map((ch) => `
              <button type="button" class="chip-btn icon-start ic-bot" data-open-conv="${esc(ch.meta.id)}">
                <span>${esc(ch.meta.agentName || 'subagent')}</span>
                <span class="muted">${fmtTok(ch.direct.totalTokens)} tok · ${ch.direct.steps} steps</span>
              </button>
            `).join('')}
          </div>
        </div>
      `
      : '';

    const dc = d.cost || {};
    const rc = r.cost || {};
    const kpiHtml = `
      <div class="kpi-grid">
        <div class="card kpi-card">
          <div class="kpi-label"><span class="kpi-label-title icon-start ic-layers">Direct Tokens</span><span>${exactFmt.format(d.steps || 0)} steps</span></div>
          <div class="kpi-value-row">
            <div class="kpi-value">${fmtTok(d.totalTokens)}</div>
            <div class="kpi-cost-group">
              <span class="kpi-cost">${fmtUSD(dc.totalUsd)}</span>
              <span class="kpi-saved">saved ${fmtUSD(dc.cacheSavedUsd, '$')}</span>
            </div>
          </div>
          <div class="kpi-subgrid">
            <div><span class="kpi-sub-label">Fresh</span><span class="kpi-sub-val c-fresh">${fmtTok(d.inputTokens)}</span></div>
            <div><span class="kpi-sub-label icon-start ic-zap">Cache</span><span class="kpi-sub-val c-cache">${fmtTok(d.cacheReadTokens)}</span></div>
            <div><span class="kpi-sub-label">Output</span><span class="kpi-sub-val c-out">${fmtTok(d.outputTokens)}</span></div>
          </div>
        </div>
        <div class="card kpi-card">
          <div class="kpi-label"><span class="kpi-label-title icon-start ic-git-branch">Rollup (+Subagents)</span><span>${sum.childCount || 0} children</span></div>
          <div class="kpi-value-row">
            <div class="kpi-value">${fmtTok(r.totalTokens)}</div>
            <div class="kpi-cost-group">
              <span class="kpi-cost">${fmtUSD(rc.totalUsd)}</span>
              <span class="kpi-saved">saved ${fmtUSD(rc.cacheSavedUsd, '$')}</span>
            </div>
          </div>
          <div class="kpi-subgrid">
            <div><span class="kpi-sub-label">Fresh</span><span class="kpi-sub-val c-fresh">${fmtTok(r.inputTokens)}</span></div>
            <div><span class="kpi-sub-label icon-start ic-zap">Cache</span><span class="kpi-sub-val c-cache">${fmtTok(r.cacheReadTokens)}</span></div>
            <div><span class="kpi-sub-label">Output</span><span class="kpi-sub-val c-out">${fmtTok(r.outputTokens)}</span></div>
          </div>
        </div>
        <div class="card kpi-card">
          <div class="kpi-label"><span class="kpi-label-title icon-start ic-activity">Context &amp; Health</span><span>${sum.toolCalls || 0} tool calls</span></div>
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
          <div class="card-head"><h3 class="icon-start ic-wrench">Tools Used in This Conversation</h3></div>
          <div class="tool-pills">
            ${detail.tools.map((t) => `<span class="badge icon-start ${toolIconClass(t.name)}"><code>${esc(t.name)}</code> · ${t.calls} calls · +${fmtTok(t.contextBloat)} bloat</span>`).join('')}
          </div>
        </div>
      `
      : '';

    const counts = {
      all: steps.length,
      user: steps.filter((s) => s.type === 'USER_INPUT').length,
      system: steps.filter((s) => s.type === 'SYSTEM_MESSAGE').length,
      model: steps.filter((s) => s.type === 'PLANNER_RESPONSE').length,
      events: steps.filter((s) => s.type === 'CHECKPOINT' || s.type === 'ERROR_MESSAGE').length,
    };

    const filterDefs = [
      ['all', String(counts.all), 'ic-list', `All steps (${counts.all})`],
      ['user', String(counts.user), 'ic-user', `User Prompts (${counts.user})`],
      ['system', String(counts.system), 'ic-settings', `System Messages (${counts.system})`],
      ['model', String(counts.model), 'ic-sparkles', `Model Steps (${counts.model})`],
      ['events', String(counts.events), 'ic-alert', `Compactions & Errors (${counts.events})`],
    ];

    const filterBarHtml = `
      <div class="step-filter-bar" role="group" aria-label="Filter conversation steps">
        ${filterDefs.map(([key, label, iconCls, tip]) => `
          <button type="button" class="step-filter-btn icon-start ${iconCls} ${state.stepFilter === key ? 'is-active' : ''}" data-step-filter="${key}" title="${esc(tip)}" aria-label="${esc(tip)}">${esc(label)}</button>
        `).join('')}
      </div>
    `;

    const visibleSteps = [...steps]
      .filter((st) => matchesStepFilter(st, state.stepFilter))
      .reverse()
      .slice(0, 250);

    const inspectorCopyMap = new Map();
    const timelineRows = visibleSteps.map((st) => {
      const expanded = state.expandedSteps.has(st.stepIndex);
      const tools = (st.tools || []).map((t) => `<span class="badge icon-start ${toolIconClass(t)}">${esc(t)}</span>`).join('');
      const preview = st.preview ? `<span class="step-preview" title="${esc(st.preview)}">${esc(st.preview)}</span>` : '';
      const note = st.errorMsg
        ? `<span class="badge badge-err icon-start ic-alert">${esc(st.errorMsg)}</span>`
        : st.type === 'CHECKPOINT'
          ? '<span class="badge badge-warn icon-start ic-archive">Compaction checkpoint</span>'
          : st.nextFreshDelta > 0
            ? `<span class="muted">+${fmtTok(st.nextFreshDelta)} bloat next</span>`
            : '';

      let inspectorRow = '';
      if (expanded) {
        const rendered = renderStepInspectorContent(m.id, st.stepIndex, state.expandedSteps.get(st.stepIndex));
        if (typeof rendered === 'string') {
          inspectorRow = `<tr class="step-inspector-row" data-inspector-for="${st.stepIndex}"><td colspan="10"><div class="step-inspector-panel">${rendered}</div></td></tr>`;
        } else {
          inspectorCopyMap.set(st.stepIndex, rendered.copyItems);
          inspectorRow = `<tr class="step-inspector-row" data-inspector-for="${st.stepIndex}"><td colspan="10">${rendered.html}</td></tr>`;
        }
      }

      const stCost = st.cost || {};
      const costCell = stCost.totalUsd > 0
        ? `<span class="c-cost">${fmtUSD(stCost.totalUsd)}</span>`
        : stCost.unpricedSteps > 0
          ? '<span class="muted">unpriced</span>'
          : '—';

      const stepModelHtml = st.model
        ? `<span class="model-cell icon-start ${modelIconClass(st.model)}">${esc(st.model)}</span>`
        : '—';

      return `
        <tr class="step-row ${expanded ? 'is-expanded' : ''}" data-step-index="${st.stepIndex}" tabindex="0" aria-expanded="${expanded}">
          <td class="num"><span class="step-caret icon" aria-hidden="true"></span> #${st.stepIndex}</td>
          <td>${stepTypeBadge(st.type)}</td>
          <td>${stepModelHtml}</td>
          <td class="num c-fresh">${fmtTok(st.inputTokens)}</td>
          <td class="num c-cache">${fmtTok(st.cacheReadTokens)}</td>
          <td class="num c-out">${fmtTok(st.outputTokens)}</td>
          <td class="num">${costCell}</td>
          <td class="num">${fmtTok(st.contextSize)}</td>
          <td><div class="tool-pills">${tools}${note}${preview}</div></td>
          <td class="num">${fmtTimeShort(st.createdAt)}</td>
        </tr>
        ${inspectorRow}
      `;
    }).join('');

    const timelineHtml = `
      <div class="card table-card">
        <div class="timeline-head">
          ${filterBarHtml}
        </div>
        <div class="table-wrap" tabindex="0">
          <table>
            <caption class="table-caption">Step-by-step timeline (newest first, up to 250 steps shown) — click any step to inspect full prompts, system messages, reasoning, and tool payloads</caption>
            <thead>
              <tr>
                <th scope="col" class="num">Step</th>
                <th scope="col">Type</th>
                <th scope="col">Model</th>
                <th scope="col" class="num">Fresh</th>
                <th scope="col" class="num">Cache</th>
                <th scope="col" class="num">Output</th>
                <th scope="col" class="num">Cost</th>
                <th scope="col" class="num">Context</th>
                <th scope="col">Actions / Preview</th>
                <th scope="col" class="num">Time</th>
              </tr>
            </thead>
            <tbody>${timelineRows || '<tr><td colspan="10" class="empty-state">No steps match this filter.</td></tr>'}</tbody>
          </table>
        </div>
      </div>
    `;

    convDialogBody.innerHTML = parentHtml + kpiHtml + ctxChartHtml + childrenHtml + toolsHtml + timelineHtml;

    if (preserveScroll) {
      convDialogBody.scrollTop = prevScroll;
    }

    for (const btn of convDialogBody.querySelectorAll('[data-open-conv]')) {
      btn.addEventListener('click', () => openConversationDetail(btn.dataset.openConv));
    }

    for (const btn of convDialogBody.querySelectorAll('[data-step-filter]')) {
      btn.addEventListener('click', () => {
        state.stepFilter = btn.dataset.stepFilter;
        renderConversationDetail(detail, true);
      });
    }

    for (const row of convDialogBody.querySelectorAll('tr.step-row')) {
      const toggleStep = () => {
        const sIdx = Number(row.dataset.stepIndex);
        if (state.expandedSteps.has(sIdx)) {
          state.expandedSteps.delete(sIdx);
          renderConversationDetail(detail, true);
        } else {
          fetchAndExpandStep(m.id, sIdx, false);
        }
      };
      row.addEventListener('click', toggleStep);
      row.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault();
          toggleStep();
        }
      });
    }

    for (const inspRow of convDialogBody.querySelectorAll('tr.step-inspector-row')) {
      const sIdx = Number(inspRow.dataset.inspectorFor);
      wireInspectorControls(inspRow, m.id, sIdx, inspectorCopyMap.get(sIdx) || []);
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
          <h3 class="icon-start ic-trending-up">Context Window Growth</h3>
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

  for (const btn of document.querySelectorAll('.chart-mode-btn')) {
    btn.addEventListener('click', () => {
      state.chartMode = btn.dataset.chartMode === 'cost' ? 'cost' : 'tokens';
      for (const b of document.querySelectorAll('.chart-mode-btn')) {
        b.classList.toggle('is-active', b === btn);
      }
      if (state.summary) {
        renderTimeChart(state.summary.timeSeries || []);
      }
    });
  }

  ratesBtn.addEventListener('click', async () => {
    if (!ratesDialog.open) {
      ratesDialog.showModal();
    }
    ratesDialogSubtitle.textContent = 'Loading active rate catalog…';
    ratesDialogBody.innerHTML = '<div class="empty-state">Loading pricing rates…</div>';
    try {
      const pricing = await fetchJSON('/api/pricing');
      ratesDialogSubtitle.textContent = `Source: ${pricing.source} · Currency: ${pricing.currency} (${pricing.unit})`;
      const rowsHtml = (pricing.rates || []).map((r) => `
        <tr>
          <td><strong class="model-cell icon-start ${modelIconClass(r.family)}">${esc(r.label)}</strong><div class="muted"><code>${esc(r.family)}</code></div></td>
          <td class="num c-fresh">${fmtRateUSD(r.inputPerMillion)}</td>
          <td class="num c-cache">${fmtRateUSD(r.cacheReadPerMillion)}</td>
          <td class="num c-out">${fmtRateUSD(r.outputPerMillion)}</td>
          <td>${esc(r.notes || '—')}</td>
        </tr>
      `).join('');
      ratesDialogBody.innerHTML = `
        <div class="card info-banner icon-start ic-info">${esc(pricing.disclaimer)}</div>
        <div class="card table-card">
          <div class="table-wrap" tabindex="0">
            <table style="min-inline-size: 560px">
              <thead>
                <tr>
                  <th scope="col">Model Family</th>
                  <th scope="col" class="num">Fresh Input / 1M</th>
                  <th scope="col" class="num">Cache Read / 1M</th>
                  <th scope="col" class="num">Output / 1M</th>
                  <th scope="col">Notes</th>
                </tr>
              </thead>
              <tbody>${rowsHtml}</tbody>
            </table>
          </div>
        </div>
      `;
    } catch (err) {
      ratesDialogBody.innerHTML = `<div class="empty-state">Failed to load pricing rates: ${esc(err.message)}</div>`;
    }
  });

  // --- Live SSE ---
  const tabId = (globalThis.crypto && typeof globalThis.crypto.randomUUID === 'function')
    ? globalThis.crypto.randomUUID()
    : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;

  let refreshTimer = null;
  let eventSource = null;
  let reconnectTimer = null;
  let reconnectAttempt = 0;
  let lastSSEActivityAt = 0;
  let closeNotified = false;

  function scheduleRefresh() {
    clearTimeout(refreshTimer);
    refreshTimer = setTimeout(refreshAll, 250);
  }

  function clearReconnectTimer() {
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
  }

  function setSSEConnected() {
    sseStatus.classList.add('is-connected');
    sseStatus.classList.remove('is-error');
    sseStatusText.textContent = '';
    sseStatusText.classList.add('icon');
    sseStatus.title = 'Live — Real-time Server-Sent Events connected';
    sseStatus.setAttribute('aria-label', 'Live — Real-time updates connected');
    lastSSEActivityAt = Date.now();
    reconnectAttempt = 0;
    clearReconnectTimer();
  }

  function scheduleManualReconnect() {
    if (closeNotified || reconnectTimer) return;
    const delay = Math.min(5000, 1500 * Math.pow(2, reconnectAttempt));
    reconnectAttempt += 1;
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null;
      if (!closeNotified) {
        connectSSE();
      }
    }, delay);
  }

  function notifyTabClose() {
    if (closeNotified) return;
    closeNotified = true;
    const url = `/api/client/close?clientId=${encodeURIComponent(tabId)}`;
    try {
      if (!navigator.sendBeacon || !navigator.sendBeacon(url)) {
        fetch(url, { method: 'POST', keepalive: true }).catch(() => {});
      }
    } catch {
      try {
        fetch(url, { method: 'POST', keepalive: true }).catch(() => {});
      } catch {
        // Best-effort beacon on unload.
      }
    }
  }

  function connectSSE() {
    clearReconnectTimer();
    if (eventSource) {
      eventSource.close();
      eventSource = null;
    }
    const es = new EventSource(`/api/events?clientId=${encodeURIComponent(tabId)}`);
    eventSource = es;
    es.addEventListener('open', () => {
      if (es !== eventSource) return;
      setSSEConnected();
    });
    es.addEventListener('update', () => {
      if (es !== eventSource) return;
      setSSEConnected();
      scheduleRefresh();
    });
    es.addEventListener('ping', () => {
      if (es !== eventSource) return;
      setSSEConnected();
    });
    es.addEventListener('error', () => {
      if (es !== eventSource) return;
      sseStatus.classList.remove('is-connected');
      sseStatus.classList.add('is-error');
      sseStatusText.classList.remove('icon');
      sseStatusText.textContent = 'Reconnecting…';
      sseStatus.title = 'Disconnected — Reconnecting to agy-stats…';
      sseStatus.setAttribute('aria-label', 'Reconnecting');
      if (es.readyState === EventSource.CLOSED) {
        scheduleManualReconnect();
      }
    });
  }

  function ensureSSEHealthy(forceReconnect) {
    if (closeNotified) return;
    const stale = lastSSEActivityAt > 0 && Date.now() - lastSSEActivityAt > 35000;
    if (forceReconnect || !eventSource || eventSource.readyState !== EventSource.OPEN || stale) {
      connectSSE();
      scheduleRefresh();
    }
  }

  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') {
      ensureSSEHealthy(false);
    }
  });
  window.addEventListener('resume', () => ensureSSEHealthy(false));
  window.addEventListener('online', () => ensureSSEHealthy(true));
  window.addEventListener('pageshow', (event) => {
    if (event.persisted || !eventSource) {
      closeNotified = false;
      ensureSSEHealthy(true);
    }
  });

  setInterval(() => {
    if (
      document.visibilityState === 'visible' &&
      !closeNotified &&
      eventSource &&
      eventSource.readyState === EventSource.OPEN &&
      lastSSEActivityAt > 0 &&
      Date.now() - lastSSEActivityAt > 60000
    ) {
      connectSSE();
    }
  }, 15000);

  window.addEventListener('pagehide', () => {
    notifyTabClose();
    clearReconnectTimer();
    if (eventSource) {
      eventSource.close();
      eventSource = null;
    }
  });

  refreshAll();
  connectSSE();
})();
