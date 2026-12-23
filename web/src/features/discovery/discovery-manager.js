import { apiFetch, apiJson } from '../../core/api.js';
import { BASEMAP_SOURCE_ID } from '../../core/config.js';
import { setModalOpen, showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import {
  fetchUserProfiles,
  getActiveProfileId,
  isAuthenticated,
  setActiveProfileId
} from '../auth/session.js';
import {
  getDiscoveryEls,
  getLevelMeta,
  isValidBbox,
  isValidCentroid,
  populateProfileSelect,
  renderAuthRequired,
  renderBreadcrumbs,
  renderErrorBanner,
  renderIndexingBanner,
  renderLevelsBar,
  renderPagination,
  renderResultsList,
  renderSummaryCard
} from './discovery-ui.js';

const POLL_INTERVAL_MS = 2500;
const MAX_POLL_ATTEMPTS = 240;

export function initDiscoveryManager(map) {
  const state = {
    isOpen: false,
    level: 'world',
    parentId: null,
    query: '',
    isGlobalSearch: false,
    visitedOnly: false,
    sort: 'coverage_desc',
    limit: 50,
    offset: 0,
    profileId: '',
    overviewLevels: [],
    lastUnitsData: null,
    pollAttempts: 0
  };

  let overviewAbort = null;
  let listAbort = null;
  let mapPreviewAbort = null;
  let pollTimer = null;
  let searchDebounceTimer = null;
  let savedLayerVisibilities = null;

  function stopPolling() {
    if (pollTimer) {
      clearTimeout(pollTimer);
      pollTimer = null;
    }
    state.pollAttempts = 0;
  }

  function abortPending() {
    if (overviewAbort) { overviewAbort.abort(); overviewAbort = null; }
    if (listAbort) { listAbort.abort(); listAbort = null; }
  }

  async function syncProfileSelect(els) {
    if (!els.profileSelect || !isAuthenticated()) return;
    const profiles = await fetchUserProfiles();
    state.profileId = state.profileId || getActiveProfileId() || '';
    populateProfileSelect(els.profileSelect, profiles, state.profileId);
  }

  function scheduleIndexingPoll(wasIndexing) {
    if (!state.isOpen || state.pollAttempts >= MAX_POLL_ATTEMPTS) return;
    pollTimer = setTimeout(async () => {
      if (!state.isOpen || !isAuthenticated()) return;
      state.pollAttempts += 1;
      const done = await loadOverview(true);
      if (done && wasIndexing && state.isOpen) loadResults();
    }, POLL_INTERVAL_MS);
  }

  async function loadOverview(isPoll) {
    const els = getDiscoveryEls();
    if (!isAuthenticated()) return false;
    if (overviewAbort) overviewAbort.abort();
    overviewAbort = new AbortController();
    const params = new URLSearchParams({ profile_id: state.profileId || 'all' });
    try {
      const data = await apiJson(`/api/discovery/overview?${params.toString()}`, {
        method: 'GET',
        signal: overviewAbort.signal
      });
      if (!state.isOpen) return false;
      state.overviewLevels = Array.isArray(data.levels) ? data.levels : [];
      renderIndexingBanner(els.indexingBanner, data.osm_dataset);
      renderLevelsBar(els.levelsBar, state.overviewLevels, state.level, state.isGlobalSearch);
      if (data.osm_dataset?.indexing_in_progress) {
        scheduleIndexingPoll(true);
        return false;
      }
      stopPolling();
      return Boolean(isPoll);
    } catch (err) {
      if (err.name === 'AbortError') return false;
      if (err.code === 'UNAUTHENTICATED') { renderAuthRequired(els); return false; }
      renderErrorBanner(els.errorBanner, `Nie udało się pobrać podsumowania: ${err.message}`);
      return false;
    }
  }

  async function loadResults() {
    const els = getDiscoveryEls();
    if (!isAuthenticated()) { renderAuthRequired(els); return; }
    if (els.toolbar) els.toolbar.style.display = 'flex';
    if (els.navRow) els.navRow.style.display = 'flex';
    if (els.resultsList && !els.resultsList.children.length) {
      els.resultsList.innerHTML = '<div class="discovery-empty-box">Ładowanie statystyk odkrycia...</div>';
    }
    if (listAbort) listAbort.abort();
    listAbort = new AbortController();
    renderErrorBanner(els.errorBanner, '');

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
      const data = await apiJson(`${urlPath}?${params.toString()}`, {
        method: 'GET',
        signal: listAbort.signal
      });
      if (!state.isOpen) return;
      if (!state.isGlobalSearch) state.lastUnitsData = data;
      updateExportButtonTooltip(els);
      renderLevelsBar(els.levelsBar, state.overviewLevels, state.level, state.isGlobalSearch);
      renderBreadcrumbs(els.breadcrumbs, els.btnBack, state, state.lastUnitsData);
      renderSummaryCard(els.summaryCard, state, data, state.overviewLevels);
      renderResultsList(els.resultsList, state, data);
      renderPagination(els.pagination, data);
    } catch (err) {
      if (err.name === 'AbortError') return;
      if (err.code === 'UNAUTHENTICATED') { renderAuthRequired(els); return; }
      renderErrorBanner(els.errorBanner, `Błąd ładowania danych: ${err.message}`);
    }
  }

  async function refreshAll() {
    const els = getDiscoveryEls();
    if (!isAuthenticated()) { renderAuthRequired(els); return; }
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
    const els = getDiscoveryEls();
    if (!els.modal) return;
    state.isOpen = true;
    setModalOpen(els.modal, true, els.searchInput);
    if (!isAuthenticated()) { renderAuthRequired(els); return; }
    syncProfileSelect(els).then(() => { if (state.isOpen) refreshAll(); });
  }

  function closeModal() {
    const els = getDiscoveryEls();
    if (!els.modal) return;
    state.isOpen = false;
    stopPolling();
    abortPending();
    if (searchDebounceTimer) { clearTimeout(searchDebounceTimer); searchDebounceTimer = null; }
    setModalOpen(els.modal, false);
  }

  function handleLevelSwitch(targetLevel) {
    const targetMeta = getLevelMeta(targetLevel);
    state.isGlobalSearch = false;
    const els = getDiscoveryEls();
    if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
    state.level = targetMeta.level;
    state.offset = 0;
    const crumbs = Array.isArray(state.lastUnitsData?.breadcrumbs) ? state.lastUnitsData.breadcrumbs : [];
    let matchedParentId = null;
    for (let i = crumbs.length - 1; i >= 0; i--) {
      if (getLevelMeta(crumbs[i].level).order < targetMeta.order) {
        matchedParentId = Number(crumbs[i].unit_id);
        break;
      }
    }
    state.parentId = targetMeta.order === 1 ? null : matchedParentId;
    loadResults();
  }

  function handleGoBack() {
    const els = getDiscoveryEls();
    if (state.isGlobalSearch) {
      state.isGlobalSearch = false;
      if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
      loadResults();
      return;
    }
    const crumbs = Array.isArray(state.lastUnitsData?.breadcrumbs) ? state.lastUnitsData.breadcrumbs : [];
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

  function exitDiscoveryMapMode() {
    if (mapPreviewAbort) {
      mapPreviewAbort.abort();
      mapPreviewAbort = null;
    }
    document.getElementById('discovery-map-exit-pill')?.remove();
    if (!map) return;
    ['discovery-map-streets-covered', 'discovery-map-streets-uncovered'].forEach((id) => {
      if (map.getLayer(id)) map.removeLayer(id);
    });
    if (map.getSource('discovery-map-streets')) map.removeSource('discovery-map-streets');
    if (savedLayerVisibilities) {
      savedLayerVisibilities.forEach((vis, id) => {
        if (map.getLayer(id)) {
          try { map.setLayoutProperty(id, 'visibility', vis); } catch {}
        }
      });
      savedLayerVisibilities = null;
    }
  }

  function showDiscoveryExitPill(label) {
    document.getElementById('discovery-map-exit-pill')?.remove();
    const pill = document.createElement('button');
    pill.id = 'discovery-map-exit-pill';
    pill.className = 'discovery-map-exit-pill';
    pill.type = 'button';
    pill.textContent = `✕ Wyjdź z podglądu odkrycia${label ? `: ${label}` : ''}`;
    pill.addEventListener('click', exitDiscoveryMapMode);
    document.body.appendChild(pill);
  }

  async function zoomMapToItem(bboxStr, centroidStr, unitId, streetId, label) {
    if (!map) return;
    let bbox = null;
    let centroid = null;
    try { if (bboxStr) bbox = JSON.parse(bboxStr); } catch {}
    try { if (centroidStr) centroid = JSON.parse(centroidStr); } catch {}
    closeModal();
    if (isValidBbox(bbox)) {
      map.fitBounds([[bbox[0], bbox[1]], [bbox[2], bbox[3]]], { padding: 48, maxZoom: 17, duration: 900 });
    } else if (isValidCentroid(centroid)) {
      map.flyTo({ center: [centroid.lon, centroid.lat], zoom: 16, duration: 900 });
    }
    if (!unitId && !streetId) return;

    exitDiscoveryMapMode();
    savedLayerVisibilities = new Map();
    const style = map.getStyle();
    const baseSources = new Set([BASEMAP_SOURCE_ID, 'world-satellite-source', 'openmaptiles', 'osm', 'carto', 'basemap', 'raster-tiles']);
    (style?.layers || []).forEach((l) => {
      if (!l || l.type === 'background' || baseSources.has(l.source)) return;
      if (String(l.id).startsWith('Podkłady/') || l.id.startsWith('discovery-map-streets')) return;
      const vis = map.getLayoutProperty(l.id, 'visibility') || 'visible';
      savedLayerVisibilities.set(l.id, vis);
      try { map.setLayoutProperty(l.id, 'visibility', 'none'); } catch {}
    });

    showDiscoveryExitPill(label);
    mapPreviewAbort = new AbortController();

    try {
      const params = new URLSearchParams({ profile_id: state.profileId || 'all' });
      if (streetId) params.set('street_id', String(streetId));
      else if (unitId) params.set('unit_id', String(unitId));
      const geojson = await apiJson(`/api/discovery/map-streets?${params.toString()}`, {
        method: 'GET',
        signal: mapPreviewAbort.signal
      });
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
    } catch (err) {
      if (err.name !== 'AbortError') {
        showToast(`Nie udało się załadować podglądu ulic: ${err.message}`);
      }
    }
  }

  function updateExportButtonTooltip(targetEls) {
    if (!targetEls?.btnExport) return;
    if (!state.isGlobalSearch && state.parentId !== null) {
      targetEls.btnExport.title = 'Eksportuj odwiedzone segmenty OSM dla bieżącej jednostki';
    } else {
      targetEls.btnExport.title = 'Eksportuj wszystkie odwiedzone segmenty OSM';
    }
  }

  function resetUnauthState(els) {
    state.level = 'world';
    state.parentId = null;
    state.query = '';
    state.isGlobalSearch = false;
    state.offset = 0;
    state.profileId = '';
    state.overviewLevels = [];
    state.lastUnitsData = null;
    if (els.searchInput) els.searchInput.value = '';
    if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
  }

  const els = getDiscoveryEls();
  els.btnClose?.addEventListener('click', closeModal);
  els.modal?.addEventListener('click', (e) => { if (e.target === els.modal) closeModal(); });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && state.isOpen) closeModal(); });

  els.profileSelect?.addEventListener('change', (e) => {
    state.profileId = e.target.value || '';
    setActiveProfileId(state.profileId);
    state.offset = 0;
    refreshAll();
  });

  els.btnRefresh?.addEventListener('click', async () => {
    if (!isAuthenticated()) return;
    els.btnRefresh.disabled = true;
    try {
      const p = new URLSearchParams({ profile_id: state.profileId || 'all' });
      await apiJson(`/api/discovery/refresh?${p.toString()}`, { method: 'POST' });
      await refreshAll();
    } catch (err) {
      renderErrorBanner(els.errorBanner, `Odświeżanie nie powiodło się: ${err.message}`);
    } finally {
      els.btnRefresh.disabled = false;
    }
  });

  els.btnExport?.addEventListener('click', async () => {
    if (!isAuthenticated()) return;
    const format = (els.exportFormatSelect?.value || 'csv').toLowerCase();
    const params = new URLSearchParams({
      profile_id: state.profileId || 'all',
      format
    });
    if (!state.isGlobalSearch && state.parentId !== null) {
      params.set('unit_id', String(state.parentId));
    }

    const origLabel = els.btnExport.textContent;
    els.btnExport.disabled = true;
    els.btnExport.textContent = 'Eksportowanie...';
    renderErrorBanner(els.errorBanner, '');

    try {
      const res = await apiFetch(`/api/discovery/export-segments?${params.toString()}`, {
        method: 'GET',
        cache: 'no-store'
      });
      if (!res.ok) {
        let msg = `HTTP ${res.status}`;
        try {
          const errData = await res.json();
          msg = errData.detail || errData.error || msg;
        } catch {
          // ignore non-JSON error body
        }
        throw new Error(msg);
      }

      const blob = await res.blob();
      const disp = res.headers.get('Content-Disposition') || '';
      const fnMatch = disp.match(/filename="([^"]+)"/i);
      const ext = format === 'geojson_line' ? 'geojson' : format === 'gpx_line' ? 'gpx' : format;
      const filename = fnMatch ? fnMatch[1] : `nnaper_visited_osm_segments.${ext}`;

      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = filename;
      document.body.appendChild(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
      showToast(`Wyeksportowano odwiedzone segmenty OSM (${format.toUpperCase()}).`, 'success');
    } catch (err) {
      renderErrorBanner(els.errorBanner, `Eksport segmentów OSM nie powiódł się: ${err.message}`);
    } finally {
      els.btnExport.disabled = false;
      els.btnExport.textContent = origLabel;
    }
  });

  els.levelsBar?.addEventListener('click', (e) => {
    const btn = e.target.closest('.discovery-level-step');
    if (btn?.dataset.level) handleLevelSwitch(btn.dataset.level);
  });
  els.btnBack?.addEventListener('click', handleGoBack);
  els.breadcrumbs?.addEventListener('click', (e) => {
    const btn = e.target.closest('.discovery-crumb-btn');
    if (!btn) return;
    state.isGlobalSearch = false;
    if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
    state.offset = 0;
    if (btn.dataset.crumbRoot) { state.level = 'world'; state.parentId = null; }
    else if (btn.dataset.crumbUnitId) {
      state.level = getLevelMeta(btn.dataset.crumbLevel).next || 'street';
      state.parentId = Number(btn.dataset.crumbUnitId);
    }
    loadResults();
  });

  els.searchInput?.addEventListener('input', () => {
    if (searchDebounceTimer) clearTimeout(searchDebounceTimer);
    searchDebounceTimer = setTimeout(() => {
      state.query = els.searchInput.value.trim();
      state.offset = 0;
      state.isGlobalSearch = Boolean(els.chkGlobalSearch?.checked && state.query.length > 0);
      loadResults();
    }, 250);
  });

  els.chkGlobalSearch?.addEventListener('change', () => {
    state.query = els.searchInput ? els.searchInput.value.trim() : state.query;
    state.isGlobalSearch = Boolean(els.chkGlobalSearch.checked && state.query.length > 0);
    if (els.chkGlobalSearch.checked && !state.query && els.searchInput) { els.searchInput.focus(); return; }
    state.offset = 0;
    loadResults();
  });

  els.sortSelect?.addEventListener('change', () => { state.sort = els.sortSelect.value || 'coverage_desc'; state.offset = 0; loadResults(); });
  els.chkVisitedOnly?.addEventListener('change', () => { state.visitedOnly = Boolean(els.chkVisitedOnly.checked); state.offset = 0; loadResults(); });

  els.resultsList?.addEventListener('click', (e) => {
    if (e.target.closest('#btn-discovery-open-login')) {
      closeModal();
      events.emit(EVENTS.MENU_EXPAND_RIGHT);
      setTimeout(() => document.getElementById('auth-input-login-user')?.focus(), 120);
      return;
    }
    const showStreetsBtn = e.target.closest('#btn-discovery-show-streets');
    if (showStreetsBtn?.dataset.parentId) {
      state.level = 'street';
      state.parentId = Number(showStreetsBtn.dataset.parentId);
      state.offset = 0;
      state.isGlobalSearch = false;
      loadResults();
      return;
    }
    const actionBtn = e.target.closest('[data-action]');
    if (!actionBtn || actionBtn.disabled) return;
    if (actionBtn.dataset.action === 'open') {
      const meta = getLevelMeta(actionBtn.dataset.level);
      const childCount = Number(actionBtn.dataset.childCount || 0);
      state.level = (meta.order >= 4 && meta.order <= 8 && childCount === 0) ? 'street' : (meta.next || 'street');
      state.parentId = Number(actionBtn.dataset.unitId);
      state.offset = 0;
      state.isGlobalSearch = false;
      state.query = '';
      if (els.searchInput) els.searchInput.value = '';
      if (els.chkGlobalSearch) els.chkGlobalSearch.checked = false;
      loadResults();
    } else if (actionBtn.dataset.action === 'streets') {
      state.level = 'street';
      state.parentId = Number(actionBtn.dataset.unitId);
      state.offset = 0;
      state.isGlobalSearch = false;
      state.query = '';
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
  });

  els.pagination?.addEventListener('click', (e) => {
    const pageBtn = e.target.closest('[data-page]');
    if (!pageBtn || pageBtn.disabled) return;
    const pageLimit = state.isGlobalSearch ? 30 : state.limit;
    state.offset = pageBtn.dataset.page === 'prev' ? Math.max(0, state.offset - pageLimit) : state.offset + pageLimit;
    loadResults();
  });

  events.on(EVENTS.DISCOVERY_OPEN, openModal);
  events.on(EVENTS.AUTH_CHANGED, () => {
    if (!isAuthenticated()) resetUnauthState(getDiscoveryEls());
    if (state.isOpen) openModal();
  });
  events.on(EVENTS.PROFILE_CHANGED, (detail) => {
    const nextId = detail?.profile_id || '';
    if (state.profileId !== nextId) {
      state.profileId = nextId;
      const curEls = getDiscoveryEls();
      if (curEls.profileSelect) curEls.profileSelect.value = nextId;
      if (state.isOpen && isAuthenticated()) refreshAll();
    }
  });
  events.on(EVENTS.EPOCHS_DELETED, () => { if (state.isOpen && isAuthenticated()) refreshAll(); });
  events.on(EVENTS.TRACKS_UPDATED, () => { if (state.isOpen && isAuthenticated()) refreshAll(); });

  return { openModal, closeModal, refreshAll, exitDiscoveryMapMode };
}
