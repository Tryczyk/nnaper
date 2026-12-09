(function (window) {
  'use strict';

  const CANONICAL_LEVELS = [
    { order: 1, level: 'world', label: 'Świat', next: 'continent' },
    { order: 2, level: 'continent', label: 'Kontynent', next: 'country' },
    { order: 3, level: 'country', label: 'Kraj', next: 'voivodeship' },
    { order: 4, level: 'voivodeship', label: 'Województwo', next: 'county' },
    { order: 5, level: 'county', label: 'Powiat', next: 'commune' },
    { order: 6, level: 'commune', label: 'Gmina', next: 'locality' },
    { order: 7, level: 'locality', label: 'Miejscowość', next: 'district' },
    { order: 8, level: 'district', label: 'Dzielnica', next: 'street' },
    { order: 9, level: 'street', label: 'Ulica', next: null }
  ];

  const LEVEL_MAP = {};
  CANONICAL_LEVELS.forEach((lvl) => {
    LEVEL_MAP[lvl.level] = lvl;
  });

  function escapeHtml(val) {
    return String(val == null ? '' : val)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;').replace(/'/g, '&#39;');
  }

  function clampPercent(pct) {
    const num = Number(pct);
    return Number.isFinite(num) ? Math.max(0, Math.min(100, num)) : 0;
  }

  function formatPercent(pct) {
    const c = clampPercent(pct);
    if (c > 0 && c < 0.001) return '<0.001%';
    if (c > 0 && c < 0.01) return `${c.toFixed(3)}%`;
    return `${c.toFixed(2)}%`;
  }

  function formatDistance(meters) {
    const m = Math.max(0, Number(meters) || 0);
    return m >= 1000 ? `${(m / 1000).toFixed(2)} km` : `${Math.round(m)} m`;
  }

  function isValidBbox(bbox) {
    return Array.isArray(bbox) && bbox.length === 4 && bbox.every((v) => typeof v === 'number' && Number.isFinite(v));
  }

  function isValidCentroid(c) {
    return Boolean(c && typeof c.lon === 'number' && Number.isFinite(c.lon) && typeof c.lat === 'number' && Number.isFinite(c.lat));
  }

  function getLevelMeta(level) {
    return LEVEL_MAP[level] || CANONICAL_LEVELS[0];
  }

  function renderAuthRequired(els) {
    if (els.levelsBar) els.levelsBar.innerHTML = '';
    if (els.breadcrumbs) els.breadcrumbs.innerHTML = '';
    if (els.summaryCard) els.summaryCard.innerHTML = '';
    if (els.pagination) els.pagination.innerHTML = '';
    if (els.indexingBanner) els.indexingBanner.style.display = 'none';
    if (els.errorBanner) els.errorBanner.style.display = 'none';
    if (els.toolbar) els.toolbar.style.display = 'none';
    if (els.navRow) els.navRow.style.display = 'none';
    if (!els.resultsList) return;
    els.resultsList.innerHTML = `
      <div class="discovery-empty-box" id="discovery-auth-prompt">
        <div style="font-size:14px; font-weight:700; color:#f8fafc;">Wymagane logowanie</div>
        <div>Zaloguj się na swoje konto, aby wyświetlić statystyki odkrycia sieci drogowej dla swoich tras GPS.</div>
        <button type="button" id="btn-discovery-open-login" class="discovery-btn discovery-btn-primary">Otwórz panel logowania</button>
      </div>`;
  }

  function renderIndexingBanner(bannerEl, dataset) {
    if (!bannerEl) return;
    if (dataset && dataset.indexing_in_progress) {
      bannerEl.style.display = 'flex';
      bannerEl.innerHTML = '<span>Indeksowanie granic OSM w toku... Widok odświeży się automatycznie po zakończeniu.</span>';
    } else {
      bannerEl.style.display = 'none';
      bannerEl.innerHTML = '';
    }
  }

  function renderErrorBanner(bannerEl, message) {
    if (!bannerEl) return;
    if (message) {
      bannerEl.style.display = 'flex';
      bannerEl.textContent = message;
    } else {
      bannerEl.style.display = 'none';
      bannerEl.textContent = '';
    }
  }

  function renderLevelsBar(container, overviewLevels, activeLevel, isGlobalSearch) {
    if (!container) return;
    const byLevel = {};
    (Array.isArray(overviewLevels) ? overviewLevels : []).forEach((item) => {
      if (item && item.level) byLevel[item.level] = item;
    });

    container.innerHTML = CANONICAL_LEVELS.map((def) => {
      const stat = byLevel[def.level] || {};
      const total = Number(stat.total_units || 0);
      const visited = Number(stat.visited_units || 0);
      const pct = clampPercent(stat.coverage_percent || 0);
      const stepPctText = pct > 0 && pct < 0.1 ? '<0.1%' : `${pct.toFixed(1)}%`;
      const activeClass = !isGlobalSearch && activeLevel === def.level ? ' active' : '';
      return `
        <button type="button" class="discovery-level-step${activeClass}" data-level="${def.level}" title="${escapeHtml(def.label)}">
          <div class="discovery-level-step-top">
            <span>${escapeHtml(def.label)}</span>
            <span class="discovery-level-step-pct">${stepPctText}</span>
          </div>
          <div class="discovery-level-step-sub">${visited} / ${total}</div>
        </button>
      `;
    }).join('');
  }

  function renderBreadcrumbs(container, backBtn, state, unitsData) {
    if (backBtn) {
      const canGoBack = Boolean(state.parentId !== null || state.isGlobalSearch || state.level !== 'world');
      backBtn.disabled = !canGoBack;
    }
    if (!container) return;

    if (state.isGlobalSearch) {
      container.innerHTML = `
        <button type="button" class="discovery-crumb-btn" data-crumb-root="1">Wszystkie poziomy (Świat)</button>
        <span class="discovery-crumb-sep">&rsaquo;</span>
        <span>Wyszukiwanie globalne</span>
      `;
      return;
    }

    const crumbs = Array.isArray(unitsData && unitsData.breadcrumbs) ? unitsData.breadcrumbs : [];
    const levelMeta = getLevelMeta(state.level);
    const parts = [
      '<button type="button" class="discovery-crumb-btn" data-crumb-root="1">Poziom główny</button>'
    ];

    crumbs.forEach((c) => {
      parts.push('<span class="discovery-crumb-sep">&rsaquo;</span>');
      parts.push(
        `<button type="button" class="discovery-crumb-btn" data-crumb-unit-id="${c.unit_id}" data-crumb-level="${escapeHtml(c.level)}">${escapeHtml(c.name)}</button>`
      );
    });

    parts.push('<span class="discovery-crumb-sep">&rsaquo;</span>');
    parts.push(`<span style="color:#f8fafc; font-weight:600;">${escapeHtml(levelMeta.label)}</span>`);
    container.innerHTML = parts.join('');
  }

  function renderSummaryCard(container, state, data, overviewLevels) {
    if (!container) return;
    if (state.isGlobalSearch) {
      const total = Number((data && data.total) || 0);
      container.innerHTML = `
        <div class="discovery-summary-top">
          <div class="discovery-summary-title">Wyszukiwanie globalne: "${escapeHtml(state.query)}"</div>
          <div class="discovery-summary-metrics"><span>Znalezionych pozycji: <strong>${total}</strong></span></div>
        </div>
      `;
      return;
    }

    const summary = (data && data.summary) || {};
    const levelMeta = getLevelMeta(state.level);
    const pct = clampPercent(summary.coverage_percent || 0);
    const totalLen = formatDistance(summary.total_length_m);
    const coveredLen = formatDistance(summary.covered_length_m);
    const totalUnits = Number(summary.total_units || 0);
    const visitedUnits = Number(summary.visited_units || 0);
    const parentName = data && data.parent && data.parent.name ? ` &mdash; ${escapeHtml(data.parent.name)}` : '';

    const overviewItem = (Array.isArray(overviewLevels) ? overviewLevels : []).find((l) => l.level === state.level);
    const partialFlag =
      summary.has_full_osm_data === false ||
      (data && data.parent && data.parent.has_full_osm_data === false) ||
      (overviewItem && overviewItem.has_full_osm_data === false);

    const partialBadge = partialFlag
      ? '<span class="discovery-badge-partial" title="Wybrany wycinek OSM nie zawiera pełnych granic dla tego poziomu">Częściowe dane OSM</span>'
      : '';

    const unitWord = state.level === 'street' ? 'ulic' : 'jednostek';

    container.innerHTML = `
      <div class="discovery-summary-top">
        <div class="discovery-summary-title">${escapeHtml(levelMeta.label)}${parentName} ${partialBadge}</div>
        <div class="discovery-summary-pct">${formatPercent(pct)}</div>
      </div>
      <div class="discovery-progress-track">
        <div class="discovery-progress-fill" style="width: ${pct.toFixed(2)}%;"></div>
      </div>
      <div class="discovery-summary-metrics">
        <span>Pokryte drogi: <strong>${coveredLen}</strong> / ${totalLen}</span>
        <span>Odwiedzone (${unitWord}): <strong>${visitedUnits}</strong> / ${totalUnits}</span>
      </div>
    `;
  }

  function renderResultRow(item) {
    const isStreet = item.level === 'street' || item.street_id !== null;
    const pct = clampPercent(item.coverage_percent || 0);
    const hasBbox = isValidBbox(item.bbox);
    const hasCentroid = isValidCentroid(item.centroid);
    const canMap = isStreet ? (hasBbox || hasCentroid) : hasBbox;

    const subParts = [];
    if (item.breadcrumbs_text) subParts.push(escapeHtml(item.breadcrumbs_text));
    else if (item.parent_name) subParts.push(escapeHtml(item.parent_name));
    if (!isStreet) {
      subParts.push(`Ulice: ${Number(item.visited_streets_count || 0)} / ${Number(item.total_streets_count || 0)}`);
    }

    const visitedBadge = item.is_visited
      ? '<span class="discovery-item-visited-tag">Odwiedzona</span>'
      : '';
    const partialBadge = item.has_full_osm_data === false
      ? '<span class="discovery-badge-partial">Częściowe OSM</span>'
      : '';

    const openBtnLabel = item.child_units_count === 0 ? 'Ulice' : 'Otwórz';
    const openBtnHtml = !isStreet && item.unit_id !== null
      ? `<button type="button" class="discovery-btn discovery-btn-primary" data-action="open" data-unit-id="${item.unit_id}" data-level="${escapeHtml(item.level)}" data-child-count="${Number(item.child_units_count || 0)}" data-name="${escapeHtml(item.name)}">${openBtnLabel}</button>`
      : '';

    const mapBtnAttrs = canMap
      ? `data-action="map" data-bbox="${hasBbox ? escapeHtml(JSON.stringify(item.bbox)) : ''}" data-centroid="${hasCentroid ? escapeHtml(JSON.stringify(item.centroid)) : ''}"`
      : 'disabled aria-disabled="true" title="Brak zasięgu geometrycznego na mapie"';

    return `
      <div class="discovery-item-row">
        <div class="discovery-item-main">
          <div class="discovery-item-name-row">
            <span class="discovery-item-name">${escapeHtml(item.name)}</span>
            <span class="discovery-item-level-tag">${escapeHtml(item.level_label || item.level)}</span>
            ${visitedBadge}
            ${partialBadge}
          </div>
          <div class="discovery-item-sub">${subParts.join(' &bull; ')}</div>
        </div>
        <div class="discovery-item-metrics">
          <div class="discovery-item-metrics-top">
            <span>${formatDistance(item.covered_length_m)} / ${formatDistance(item.total_length_m)}</span>
            <strong>${formatPercent(pct)}</strong>
          </div>
          <div class="discovery-progress-track">
            <div class="discovery-progress-fill" style="width: ${pct.toFixed(2)}%;"></div>
          </div>
        </div>
        <div class="discovery-item-actions">
          ${openBtnHtml}
          <button type="button" class="discovery-btn" ${mapBtnAttrs}>Mapa</button>
        </div>
      </div>
    `;
  }

  function renderResultsList(container, state, data) {
    if (!container) return;
    const items = Array.isArray(data && data.items) ? data.items : [];
    if (items.length === 0) {
      const levelMeta = getLevelMeta(state.level);
      const hasParent = Boolean(data && data.parent && data.parent.unit_id);
      const canFallbackStreets = Boolean(
        !state.isGlobalSearch &&
        hasParent &&
        levelMeta.order >= 4 &&
        levelMeta.order <= 8 &&
        (data.fallback_street_available === true || (!state.query && !state.visitedOnly))
      );

      let msg = 'Brak wyników spełniających kryteria.';
      if (!state.isGlobalSearch && !state.query && !state.visitedOnly && levelMeta.order >= 4 && levelMeta.order <= 8) {
        msg = 'Brak podjednostek na tym poziomie w danych OSM.';
      }

      const ctaHtml = canFallbackStreets
        ? `<button type="button" id="btn-discovery-show-streets" class="discovery-btn discovery-btn-accent" data-parent-id="${data.parent.unit_id}">Pokaż ulice</button>`
        : '';

      container.innerHTML = `
        <div class="discovery-empty-box">
          <div>${escapeHtml(msg)}</div>
          ${ctaHtml}
        </div>
      `;
      return;
    }

    container.innerHTML = items.map(renderResultRow).join('');
  }

  function renderPagination(container, data) {
    if (!container) return;
    const total = Number((data && data.total) || 0);
    const limit = Number((data && data.limit) || 50);
    const offset = Number((data && data.offset) || 0);
    if (total <= 0) {
      container.innerHTML = '';
      return;
    }
    const from = offset + 1;
    const to = Math.min(total, offset + limit);
    const hasPrev = offset > 0;
    const hasNext = offset + limit < total;

    container.innerHTML = `
      <span>Wyświetlono ${from}&ndash;${to} z ${total}</span>
      <div style="display:flex; gap:6px;">
        <button type="button" class="discovery-btn" data-page="prev" ${hasPrev ? '' : 'disabled'}>Poprzednia</button>
        <button type="button" class="discovery-btn" data-page="next" ${hasNext ? '' : 'disabled'}>Następna</button>
      </div>
    `;
  }

  function getEls() {
    const g = (id) => window.document.getElementById(id);
    return {
      modal: g('discovery-stats-modal'), profileSelect: g('discovery-profile-select'),
      btnRefresh: g('btn-discovery-refresh'), btnClose: g('btn-close-discovery'),
      indexingBanner: g('discovery-indexing-banner'), errorBanner: g('discovery-error-banner'),
      levelsBar: g('discovery-levels-bar'), navRow: g('discovery-nav-row'),
      btnBack: g('btn-discovery-back'), breadcrumbs: g('discovery-breadcrumbs'),
      toolbar: g('discovery-toolbar'), searchInput: g('discovery-search-input'),
      chkGlobalSearch: g('chk-discovery-global-search'), sortSelect: g('discovery-sort-select'),
      chkVisitedOnly: g('chk-discovery-visited-only'), summaryCard: g('discovery-summary-card'),
      resultsList: g('discovery-results-list'), pagination: g('discovery-pagination')
    };
  }

  function populateProfileSelect(selectEl, profiles, activeId) {
    if (!selectEl) return;
    const opts = ['<option value="">Wszystkie profile</option>'];
    (Array.isArray(profiles) ? profiles : []).forEach((p) => {
      const sel = p.profile_id === activeId ? ' selected' : '';
      opts.push(`<option value="${escapeHtml(p.profile_id)}"${sel}>${escapeHtml(p.name || 'Profil')}</option>`);
    });
    selectEl.innerHTML = opts.join('');
    selectEl.value = activeId || '';
  }

  window.DiscoveryUI = {
    CANONICAL_LEVELS, getLevelMeta, isValidBbox, isValidCentroid, getEls, populateProfileSelect,
    renderAuthRequired, renderIndexingBanner, renderErrorBanner, renderLevelsBar,
    renderBreadcrumbs, renderSummaryCard, renderResultsList, renderPagination
  };
})(window);
