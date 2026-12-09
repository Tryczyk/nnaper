(function (window, document) {
  'use strict';

  const POLL_INTERVAL_MS = 2500;
  const MAX_POLL_ATTEMPTS = 240;

  const state = {
    isOpen: false, level: 'world', parentId: null, query: '', isGlobalSearch: false,
    visitedOnly: false, sort: 'coverage_desc', limit: 50, offset: 0,
    profileId: '', overviewLevels: [], lastUnitsData: null, pollAttempts: 0
  };

  let overviewAbort = null;
  let listAbort = null;
  let pollTimer = null;
  let searchDebounceTimer = null;

  const getApiBase = () => (window.NNAPER_CONFIG?.API_BASE_URL || 'http://localhost:8000').replace(/\/$/, '');
  const getToken = () => (typeof window.getAuthToken === 'function' ? window.getAuthToken() : '');
  const getEls = () => window.DiscoveryUI.getEls();

  function stopPolling() {
    if (pollTimer) { clearTimeout(pollTimer); pollTimer = null; }
    state.pollAttempts = 0;
  }

  function abortPending() {
    if (overviewAbort) { overviewAbort.abort(); overviewAbort = null; }
    if (listAbort) { listAbort.abort(); listAbort = null; }
  }

  async function apiFetch(path, options, signal) {
    const token = getToken();
    if (!token) { const e = new Error('UNAUTHENTICATED'); e.code = 'UNAUTHENTICATED'; throw e; }
    const headers = Object.assign({ Authorization: `Bearer ${token}` }, (options && options.headers) || {});
    const res = await fetch(`${getApiBase()}${path}`, Object.assign({}, options, { headers, signal }));
    if (res.status === 401) { const e = new Error('UNAUTHENTICATED'); e.code = 'UNAUTHENTICATED'; throw e; }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.detail || data.error || `HTTP ${res.status}`);
    return data;
  }

  async function syncProfileSelect(els) {
    if (!els.profileSelect || !getToken()) return;
    const profiles = typeof window.fetchUserProfiles === 'function' ? await window.fetchUserProfiles() : [];
    const current = state.profileId || (typeof window.getActiveProfileId === 'function' ? window.getActiveProfileId() : '');
    state.profileId = current || '';
    window.DiscoveryUI.populateProfileSelect(els.profileSelect, profiles, state.profileId);
  }

  function scheduleIndexingPoll(wasIndexing) {
    if (!state.isOpen || state.pollAttempts >= MAX_POLL_ATTEMPTS) return;
    pollTimer = setTimeout(async () => {
      if (!state.isOpen || !getToken()) return;
      state.pollAttempts += 1;
      const done = await loadOverview(true);
      if (done && wasIndexing && state.isOpen) loadResults();
    }, POLL_INTERVAL_MS);
  }

  async function loadOverview(isPoll) {
    const els = getEls();
    if (!getToken()) return false;
    if (overviewAbort) overviewAbort.abort();
    overviewAbort = new AbortController();
    const params = new URLSearchParams({ profile_id: state.profileId || 'all' });
    try {
      const data = await apiFetch(`/api/discovery/overview?${params.toString()}`, { method: 'GET' }, overviewAbort.signal);
      if (!state.isOpen) return false;
      state.overviewLevels = Array.isArray(data.levels) ? data.levels : [];
      window.DiscoveryUI.renderIndexingBanner(els.indexingBanner, data.osm_dataset);
      window.DiscoveryUI.renderLevelsBar(els.levelsBar, state.overviewLevels, state.level, state.isGlobalSearch);
      if (data.osm_dataset && data.osm_dataset.indexing_in_progress) { scheduleIndexingPoll(true); return false; }
      stopPolling();
      return Boolean(isPoll);
    } catch (err) {
      if (err.name === 'AbortError') return false;
      if (err.code === 'UNAUTHENTICATED') { window.DiscoveryUI.renderAuthRequired(els); return false; }
      window.DiscoveryUI.renderErrorBanner(els.errorBanner, `Nie udało się pobrać podsumowania: ${err.message}`);
      return false;
    }
  }

  async function loadResults() {
    const els = getEls();
    if (!getToken()) { window.DiscoveryUI.renderAuthRequired(els); return; }
    if (els.toolbar) els.toolbar.style.display = 'flex';
    if (els.navRow) els.navRow.style.display = 'flex';
    if (els.resultsList && !els.resultsList.children.length) {
      els.resultsList.innerHTML = '<div class="discovery-empty-box">Ładowanie statystyk odkrycia...</div>';
    }
    if (listAbort) listAbort.abort();
    listAbort = new AbortController();
    window.DiscoveryUI.renderErrorBanner(els.errorBanner, '');

    const pageLimit = state.isGlobalSearch ? 30 : state.limit;
    const params = new URLSearchParams({
      profile_id: state.profileId || 'all',
      visited_only: state.visitedOnly ? 'true' : 'false',
      limit: String(pageLimit),
      offset: String(state.offset)
    });
    let urlPath = '/api/discovery/units';
    if (state.isGlobalSearch) {
      urlPath = '/api/discovery/search';
      params.set('q', state.query);
      params.set('level', 'all');
    } else {
      params.set('level', state.level);
      if (state.parentId !== null) params.set('parent_id', String(state.parentId));
      if (state.query) params.set('q', state.query);
      params.set('sort', state.sort);
    }

    try {
      const data = await apiFetch(`${urlPath}?${params.toString()}`, { method: 'GET' }, listAbort.signal);
      if (!state.isOpen) return;
      if (!state.isGlobalSearch) state.lastUnitsData = data;
      window.DiscoveryUI.renderLevelsBar(els.levelsBar, state.overviewLevels, state.level, state.isGlobalSearch);
      window.DiscoveryUI.renderBreadcrumbs(els.breadcrumbs, els.btnBack, state, state.lastUnitsData);
      window.DiscoveryUI.renderSummaryCard(els.summaryCard, state, data, state.overviewLevels);
      window.DiscoveryUI.renderResultsList(els.resultsList, state, data);
      window.DiscoveryUI.renderPagination(els.pagination, data);
    } catch (err) {
      if (err.name === 'AbortError') return;
      if (err.code === 'UNAUTHENTICATED') { window.DiscoveryUI.renderAuthRequired(els); return; }
      window.DiscoveryUI.renderErrorBanner(els.errorBanner, `Błąd ładowania danych: ${err.message}`);
    }
  }

  async function refreshAll() {
    const els = getEls();
    if (!getToken()) { window.DiscoveryUI.renderAuthRequired(els); return; }
    if (els.toolbar) els.toolbar.style.display = 'flex';
    if (els.navRow) els.navRow.style.display = 'flex';
    if (els.resultsList) {
      els.resultsList.innerHTML = '<div class="discovery-empty-box">Ładowanie statystyk odkrycia...</div>';
    }
    await loadOverview(false);
    if (!state.isOpen || pollTimer) return;
    await loadResults();
  }

  function openModal() {
    const els = getEls();
    if (!els.modal) return;
    state.isOpen = true;
    els.modal.style.display = 'flex';
    els.modal.setAttribute('aria-hidden', 'false');
    if (!getToken()) { window.DiscoveryUI.renderAuthRequired(els); return; }
    syncProfileSelect(els).then(() => { if (state.isOpen) refreshAll(); });
  }

  function closeModal() {
    const els = getEls();
    if (!els.modal) return;
    state.isOpen = false;
    stopPolling();
    abortPending();
    if (searchDebounceTimer) { clearTimeout(searchDebounceTimer); searchDebounceTimer = null; }
    if (document.activeElement && els.modal.contains(document.activeElement) && typeof document.activeElement.blur === 'function') {
      document.activeElement.blur();
    }
    els.modal.setAttribute('aria-hidden', 'true');
    els.modal.style.display = 'none';
  }

  function handleLevelSwitch(targetLevel) {
    const targetMeta = window.DiscoveryUI.getLevelMeta(targetLevel);
    state.isGlobalSearch = false;
    const els = getEls();
    if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
    state.level = targetMeta.level;
    state.offset = 0;
    const crumbs = (state.lastUnitsData && Array.isArray(state.lastUnitsData.breadcrumbs)) ? state.lastUnitsData.breadcrumbs : [];
    let matchedParentId = null;
    for (let i = crumbs.length - 1; i >= 0; i--) {
      if (window.DiscoveryUI.getLevelMeta(crumbs[i].level).order < targetMeta.order) {
        matchedParentId = Number(crumbs[i].unit_id);
        break;
      }
    }
    state.parentId = targetMeta.order === 1 ? null : matchedParentId;
    loadResults();
  }

  function handleGoBack() {
    const els = getEls();
    if (state.isGlobalSearch) {
      state.isGlobalSearch = false;
      if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
      loadResults();
      return;
    }
    const crumbs = (state.lastUnitsData && Array.isArray(state.lastUnitsData.breadcrumbs)) ? state.lastUnitsData.breadcrumbs : [];
    if (crumbs.length >= 2) {
      state.level = crumbs[crumbs.length - 1].level;
      state.parentId = Number(crumbs[crumbs.length - 2].unit_id);
    } else if (crumbs.length === 1) {
      state.level = crumbs[0].level;
      state.parentId = null;
    } else {
      state.level = 'world';
      state.parentId = null;
    }
    state.offset = 0;
    loadResults();
  }

  let savedLayerVisibilities = null;

  function exitDiscoveryMapMode() {
    const map = window.mapInstance || window.map;
    const pill = document.getElementById('discovery-map-exit-pill');
    if (pill) pill.remove();
    if (!map) return;
    ['discovery-map-streets-covered', 'discovery-map-streets-uncovered'].forEach((id) => {
      if (map.getLayer(id)) map.removeLayer(id);
    });
    if (map.getSource('discovery-map-streets')) map.removeSource('discovery-map-streets');
    if (savedLayerVisibilities) {
      savedLayerVisibilities.forEach((vis, id) => {
        if (map.getLayer(id)) {
          try { map.setLayoutProperty(id, 'visibility', vis); } catch (_) {}
        }
      });
      savedLayerVisibilities = null;
    }
  }

  function showDiscoveryExitPill(label) {
    let pill = document.getElementById('discovery-map-exit-pill');
    if (pill) pill.remove();
    pill = document.createElement('button');
    pill.id = 'discovery-map-exit-pill';
    pill.type = 'button';
    pill.textContent = `✕ Wyjdź z podglądu odkrycia${label ? `: ${label}` : ''}`;
    Object.assign(pill.style, {
      position: 'fixed', bottom: '28px', left: '50%', transform: 'translateX(-50%)',
      zIndex: '9999', padding: '8px 16px', borderRadius: '999px',
      background: '#0f172a', color: '#38bdf8', border: '1px solid #38bdf8',
      fontSize: '12.5px', fontWeight: '700', cursor: 'pointer',
      boxShadow: '0 8px 24px rgba(0,0,0,0.65)'
    });
    pill.addEventListener('click', exitDiscoveryMapMode);
    document.body.appendChild(pill);
  }

  async function zoomMapToItem(bboxStr, centroidStr, unitId, streetId, label) {
    const map = window.mapInstance || window.map;
    if (!map) return;
    let bbox = null;
    let centroid = null;
    try { if (bboxStr) bbox = JSON.parse(bboxStr); } catch (_) {}
    try { if (centroidStr) centroid = JSON.parse(centroidStr); } catch (_) {}
    closeModal();
    if (window.DiscoveryUI.isValidBbox(bbox)) {
      map.fitBounds([[bbox[0], bbox[1]], [bbox[2], bbox[3]]], { padding: 48, maxZoom: 17, duration: 900 });
    } else if (window.DiscoveryUI.isValidCentroid(centroid)) {
      map.flyTo({ center: [centroid.lon, centroid.lat], zoom: 16, duration: 900 });
    }

    if (!unitId && !streetId) return;

    exitDiscoveryMapMode();
    savedLayerVisibilities = new Map();
    const style = map.getStyle();
    const baseSources = new Set(['openmaptiles', 'osm', 'carto', 'basemap', 'raster-tiles']);
    (style && style.layers ? style.layers : []).forEach((l) => {
      if (!l || l.type === 'background' || baseSources.has(l.source)) return;
      // Podkłady (ortofotomapa/satelita) zostają bez zmian
      if (String(l.id).startsWith('Podkłady/')) return;
      if (l.id.startsWith('discovery-map-streets')) return;
      const vis = map.getLayoutProperty(l.id, 'visibility') || 'visible';
      savedLayerVisibilities.set(l.id, vis);
      try { map.setLayoutProperty(l.id, 'visibility', 'none'); } catch (_) {}
    });

    showDiscoveryExitPill(label);

    try {
      const params = new URLSearchParams({ profile_id: state.profileId || 'all' });
      if (streetId) params.set('street_id', String(streetId));
      else if (unitId) params.set('unit_id', String(unitId));
      const geojson = await apiFetch(`/api/discovery/map-streets?${params.toString()}`, { method: 'GET' });
      if (!document.getElementById('discovery-map-exit-pill')) return;
      map.addSource('discovery-map-streets', { type: 'geojson', data: geojson });
      map.addLayer({
        id: 'discovery-map-streets-uncovered',
        type: 'line',
        source: 'discovery-map-streets',
        filter: ['==', ['get', 'covered'], false],
        paint: { 'line-color': '#64748b', 'line-width': 3, 'line-opacity': 0.85 }
      });
      map.addLayer({
        id: 'discovery-map-streets-covered',
        type: 'line',
        source: 'discovery-map-streets',
        filter: ['==', ['get', 'covered'], true],
        paint: { 'line-color': '#38bdf8', 'line-width': 4, 'line-opacity': 0.95 }
      });
    } catch (_) {}
  }

  function resetUnauthState(els) {
    state.level = 'world'; state.parentId = null; state.query = ''; state.isGlobalSearch = false;
    state.offset = 0; state.profileId = ''; state.overviewLevels = []; state.lastUnitsData = null;
    if (els.searchInput) els.searchInput.value = '';
    if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
  }

  function handleResultsClick(e, els) {
    if (e.target.closest('#btn-discovery-open-login')) {
      closeModal();
      if (typeof window.expandRightMenu === 'function') window.expandRightMenu();
      else document.getElementById('menu-right')?.classList.remove('collapsed');
      setTimeout(() => document.getElementById('auth-input-login-user')?.focus(), 120);
      return;
    }
    const showStreetsBtn = e.target.closest('#btn-discovery-show-streets');
    if (showStreetsBtn && showStreetsBtn.dataset.parentId) {
      state.level = 'street'; state.parentId = Number(showStreetsBtn.dataset.parentId);
      state.offset = 0; state.isGlobalSearch = false; loadResults();
      return;
    }
    const actionBtn = e.target.closest('[data-action]');
    if (!actionBtn || actionBtn.disabled) return;
    if (actionBtn.dataset.action === 'open') {
      const meta = window.DiscoveryUI.getLevelMeta(actionBtn.dataset.level);
      const childCount = Number(actionBtn.dataset.childCount || 0);
      state.level = (meta.order >= 4 && meta.order <= 8 && childCount === 0) ? 'street' : (meta.next || 'street');
      state.parentId = Number(actionBtn.dataset.unitId);
      state.offset = 0; state.isGlobalSearch = false; state.query = '';
      if (els.searchInput) els.searchInput.value = '';
      if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
      loadResults();
    } else if (actionBtn.dataset.action === 'streets') {
      state.level = 'street';
      state.parentId = Number(actionBtn.dataset.unitId);
      state.offset = 0; state.isGlobalSearch = false; state.query = '';
      if (els.searchInput) els.searchInput.value = '';
      if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
      loadResults();
    } else if (actionBtn.dataset.action === 'map') {
      zoomMapToItem(
        actionBtn.dataset.bbox || '',
        actionBtn.dataset.centroid || '',
        actionBtn.dataset.unitId || '',
        actionBtn.dataset.streetId || '',
        actionBtn.dataset.name || ''
      );
    }
  }

  function bindEvents() {
    const els = getEls();
    document.addEventListener('click', (e) => {
      if (e.target.closest('#btn-open-discovery-panel') || e.target.closest('#btn-open-discovery-stats')) openModal();
    });
    if (els.btnClose) els.btnClose.addEventListener('click', closeModal);
    if (els.modal) els.modal.addEventListener('click', (e) => { if (e.target === els.modal) closeModal(); });
    document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && state.isOpen) closeModal(); });

    if (els.profileSelect) {
      els.profileSelect.addEventListener('change', (e) => {
        state.profileId = e.target.value || '';
        if (typeof window.setActiveProfileId === 'function') window.setActiveProfileId(state.profileId);
        state.offset = 0; refreshAll();
      });
    }
    if (els.btnRefresh) {
      els.btnRefresh.addEventListener('click', async () => {
        if (!getToken()) return;
        els.btnRefresh.disabled = true;
        try {
          const p = new URLSearchParams({ profile_id: state.profileId || 'all' });
          await apiFetch(`/api/discovery/refresh?${p.toString()}`, { method: 'POST' });
          await refreshAll();
        } catch (err) {
          window.DiscoveryUI.renderErrorBanner(els.errorBanner, `Odświeżanie nie powiodło się: ${err.message}`);
        } finally { els.btnRefresh.disabled = false; }
      });
    }
    if (els.levelsBar) {
      els.levelsBar.addEventListener('click', (e) => {
        const btn = e.target.closest('.discovery-level-step');
        if (btn && btn.dataset.level) handleLevelSwitch(btn.dataset.level);
      });
    }
    if (els.btnBack) els.btnBack.addEventListener('click', handleGoBack);
    if (els.breadcrumbs) {
      els.breadcrumbs.addEventListener('click', (e) => {
        const btn = e.target.closest('.discovery-crumb-btn');
        if (!btn) return;
        state.isGlobalSearch = false;
        if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
        state.offset = 0;
        if (btn.dataset.crumbRoot) { state.level = 'world'; state.parentId = null; }
        else if (btn.dataset.crumbUnitId) {
          state.level = window.DiscoveryUI.getLevelMeta(btn.dataset.crumbLevel).next || 'street';
          state.parentId = Number(btn.dataset.crumbUnitId);
        }
        loadResults();
      });
    }
    if (els.searchInput) {
      els.searchInput.addEventListener('input', () => {
        if (searchDebounceTimer) clearTimeout(searchDebounceTimer);
        searchDebounceTimer = setTimeout(() => {
          state.query = els.searchInput.value.trim();
          state.offset = 0;
          state.isGlobalSearch = Boolean(els.chkGlobalSearch && els.chkGlobalSearch.checked && state.query.length > 0);
          loadResults();
        }, 250);
      });
    }
    if (els.chkGlobalSearch) {
      els.chkGlobalSearch.addEventListener('change', () => {
        state.query = els.searchInput ? els.searchInput.value.trim() : state.query;
        state.isGlobalSearch = Boolean(els.chkGlobalSearch.checked && state.query.length > 0);
        if (els.chkGlobalSearch.checked && !state.query && els.searchInput) { els.searchInput.focus(); return; }
        state.offset = 0; loadResults();
      });
    }
    if (els.sortSelect) els.sortSelect.addEventListener('change', () => { state.sort = els.sortSelect.value || 'coverage_desc'; state.offset = 0; loadResults(); });
    if (els.chkVisitedOnly) els.chkVisitedOnly.addEventListener('change', () => { state.visitedOnly = Boolean(els.chkVisitedOnly.checked); state.offset = 0; loadResults(); });
    if (els.resultsList) els.resultsList.addEventListener('click', (e) => handleResultsClick(e, els));
    if (els.pagination) {
      els.pagination.addEventListener('click', (e) => {
        const pageBtn = e.target.closest('[data-page]');
        if (!pageBtn || pageBtn.disabled) return;
        const pageLimit = state.isGlobalSearch ? 30 : state.limit;
        state.offset = pageBtn.dataset.page === 'prev' ? Math.max(0, state.offset - pageLimit) : state.offset + pageLimit;
        loadResults();
      });
    }

    window.addEventListener('nnaper_auth_changed', () => { if (!getToken()) resetUnauthState(els); if (state.isOpen) openModal(); });
    window.addEventListener('nnaper_profile_changed', (e) => {
      const nextId = (e.detail && e.detail.profile_id) || '';
      if (state.profileId !== nextId) {
        state.profileId = nextId;
        if (els.profileSelect) els.profileSelect.value = nextId;
        if (state.isOpen && getToken()) refreshAll();
      }
    });
    window.addEventListener('nnaper_epochs_deleted', () => { if (state.isOpen && getToken()) refreshAll(); });
    window.addEventListener('nnaper_tracks_updated', () => { if (state.isOpen && getToken()) refreshAll(); });
  }

  window.openDiscoveryStatsModal = openModal;
  window.closeDiscoveryStatsModal = closeModal;
  window.DiscoveryManager = { openModal, closeModal, refreshAll };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', bindEvents);
  else bindEvents();
})(window, document);
