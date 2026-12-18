import { apiJson } from '../../core/api.js';
import { escapeHtml, setModalOpen, showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { isAuthenticated } from '../auth/session.js';

const ICON_PRESETS = [
  { id: 'home', label: 'Dom', glyph: 'D' },
  { id: 'work', label: 'Praca', glyph: 'P' },
  { id: 'star', label: 'Ulubione', glyph: '*' },
  { id: 'parking', label: 'Parking', glyph: 'P' },
  { id: 'fuel', label: 'Paliwo', glyph: 'F' },
  { id: 'pin', label: 'Punkt', glyph: '•' }
];

let cachedPlaces = [];
let cachedRoutes = [];
let cacheLoadedForUser = false;

export function getCachedSavedPlaces() {
  return cachedPlaces.slice();
}

export function getCachedSavedRoutes() {
  return cachedRoutes.slice();
}

export function resetSavedItemsCacheForTests() {
  cachedPlaces = [];
  cachedRoutes = [];
  cacheLoadedForUser = false;
}

export function iconGlyph(icon) {
  return ICON_PRESETS.find((p) => p.id === icon)?.glyph || '•';
}

export function normalizeSavedRoutePayload(name, routePoints, routePreferences, avoidPoints, lastRoute) {
  const waypoints = (Array.isArray(routePoints) ? routePoints : [])
    .filter((p) => p?.place && Number.isFinite(Number(p.place.lat)) && Number.isFinite(Number(p.place.lon)))
    .map((p) => ({
      name: String(p.place.name || p.place.display_name || `${Number(p.place.lat).toFixed(4)}, ${Number(p.place.lon).toFixed(4)}`).slice(0, 160),
      display_name: String(p.place.display_name || p.place.name || '').slice(0, 220),
      lat: Number(p.place.lat),
      lon: Number(p.place.lon)
    }));

  return {
    name: String(name || '').trim().slice(0, 120),
    waypoints,
    preferences: routePreferences ? { ...routePreferences } : {},
    avoid_points: Array.isArray(avoidPoints) ? avoidPoints.map((a) => ({
      lon: Number(a.lon),
      lat: Number(a.lat),
      radius_m: Number(a.radius_m) || 300
    })) : [],
    distance_m: Number(lastRoute?.distance || 0),
    duration_s: Number(lastRoute?.duration || 0)
  };
}

export async function fetchSavedPlaces() {
  if (!isAuthenticated()) {
    cachedPlaces = [];
    return [];
  }
  const data = await apiJson('/api/saved/places', { method: 'GET' });
  cachedPlaces = Array.isArray(data?.places) ? data.places : [];
  return cachedPlaces.slice();
}

export async function fetchSavedRoutes() {
  if (!isAuthenticated()) {
    cachedRoutes = [];
    return [];
  }
  const data = await apiJson('/api/saved/routes', { method: 'GET' });
  cachedRoutes = Array.isArray(data?.routes) ? data.routes : [];
  return cachedRoutes.slice();
}

export async function refreshSavedItemsCache() {
  if (!isAuthenticated()) {
    cachedPlaces = [];
    cachedRoutes = [];
    cacheLoadedForUser = false;
    return { places: [], routes: [] };
  }
  const [places, routes] = await Promise.all([fetchSavedPlaces(), fetchSavedRoutes()]);
  cacheLoadedForUser = true;
  return { places, routes };
}

export async function createSavedPlace(payload) {
  const data = await apiJson('/api/saved/places', { method: 'POST', json: payload });
  if (data?.place) {
    cachedPlaces = [data.place, ...cachedPlaces.filter((p) => p.place_id !== data.place.place_id)];
    events.emit(EVENTS.SAVED_ITEMS_UPDATED);
  }
  return data?.place || null;
}

export async function deleteSavedPlace(placeId) {
  await apiJson(`/api/saved/places/${encodeURIComponent(placeId)}`, { method: 'DELETE' });
  cachedPlaces = cachedPlaces.filter((p) => p.place_id !== placeId);
  events.emit(EVENTS.SAVED_ITEMS_UPDATED);
}

export async function createSavedRoute(payload) {
  const data = await apiJson('/api/saved/routes', { method: 'POST', json: payload });
  if (data?.route) {
    cachedRoutes = [data.route, ...cachedRoutes.filter((r) => r.route_id !== data.route.route_id)];
    events.emit(EVENTS.SAVED_ITEMS_UPDATED);
  }
  return data?.route || null;
}

export async function deleteSavedRoute(routeId) {
  await apiJson(`/api/saved/routes/${encodeURIComponent(routeId)}`, { method: 'DELETE' });
  cachedRoutes = cachedRoutes.filter((r) => r.route_id !== routeId);
  events.emit(EVENTS.SAVED_ITEMS_UPDATED);
}

export function promptAndSavePlace(place) {
  if (!isAuthenticated()) {
    showToast('Zaloguj się, aby zapisać miejsce na koncie.');
    return;
  }
  const lat = Number(place?.lat);
  const lon = Number(place?.lon);
  if (!Number.isFinite(lat) || !Number.isFinite(lon)) {
    showToast('Nieprawidłowe współrzędne miejsca.');
    return;
  }

  let modal = document.getElementById('nnaper-save-place-modal');
  if (!modal) {
    modal = document.createElement('div');
    modal.id = 'nnaper-save-place-modal';
    modal.className = 'export-modal-backdrop';
    modal.style.display = 'none';
    modal.setAttribute('aria-hidden', 'true');
    modal.innerHTML = `
      <div class="export-modal save-place-modal-card" role="dialog" aria-modal="true" aria-labelledby="save-place-title">
        <div class="settings-modal-header">
          <h3 id="save-place-title" class="settings-modal-title">Zapisz ulubione miejsce</h3>
          <button type="button" id="btn-close-save-place" class="export-close-btn" aria-label="Zamknij">&times;</button>
        </div>
        <form id="save-place-form" class="save-place-form">
          <div id="save-place-presets" class="save-place-presets"></div>
          <label class="settings-field-label">
            <span>Nazwa własna</span>
            <input type="text" id="inp-save-place-name" class="settings-dark-input" maxlength="120" required />
          </label>
          <div class="settings-actions-row">
            <span id="save-place-feedback" class="settings-save-feedback"></span>
            <button type="submit" id="btn-confirm-save-place" class="export-btn-primary settings-save-btn">Zapisz miejsce</button>
          </div>
        </form>
      </div>
    `;
    document.body.appendChild(modal);
  }

  const form = modal.querySelector('#save-place-form');
  const presetsWrap = modal.querySelector('#save-place-presets');
  const nameInp = modal.querySelector('#inp-save-place-name');
  const feedbackEl = modal.querySelector('#save-place-feedback');
  const btnClose = modal.querySelector('#btn-close-save-place');

  let selectedIcon = 'pin';
  let selectedLabel = '';
  nameInp.value = String(place.name || place.display_name || 'Zapisane miejsce').slice(0, 120);
  feedbackEl.textContent = '';

  const renderPresets = () => {
    presetsWrap.innerHTML = '';
    ICON_PRESETS.forEach((pr) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = `saved-preset-chip ${selectedIcon === pr.id ? 'active' : ''}`;
      btn.textContent = pr.label;
      btn.addEventListener('click', () => {
        selectedIcon = pr.id;
        selectedLabel = pr.label;
        if (pr.id === 'home' || pr.id === 'work') nameInp.value = pr.label;
        renderPresets();
      });
      presetsWrap.appendChild(btn);
    });
  };
  renderPresets();

  const closeModal = () => setModalOpen(modal, false);
  btnClose.onclick = closeModal;
  modal.onclick = (e) => { if (e.target === modal) closeModal(); };
  form.onsubmit = async (e) => {
    e.preventDefault();
    const cleanName = nameInp.value.trim();
    if (!cleanName) return;
    const submitBtn = modal.querySelector('#btn-confirm-save-place');
    submitBtn.disabled = true;
    feedbackEl.textContent = 'Zapisywanie...';
    try {
      await createSavedPlace({
        name: cleanName,
        label: selectedLabel || cleanName,
        icon: selectedIcon,
        address: String(place.display_name || place.address || '').slice(0, 255),
        lat,
        lon
      });
      closeModal();
      showToast(`Zapisano miejsce: ${cleanName}`);
    } catch (err) {
      feedbackEl.textContent = err?.message || 'Nie udało się zapisać miejsca.';
    } finally {
      submitBtn.disabled = false;
    }
  };

  setModalOpen(modal, true);
  nameInp.focus();
}

export function mountSavedItemsPlannerUI({
  placesBar,
  routesSection,
  btnSaveRoute,
  getRouteState,
  onSelectSavedPlace,
  onLoadSavedRoute
}) {
  function renderPlaces() {
    if (!placesBar) return;
    placesBar.innerHTML = '';
    if (!isAuthenticated()) {
      placesBar.hidden = true;
      return;
    }
    placesBar.hidden = false;
    if (!cachedPlaces.length) {
      const hint = document.createElement('span');
      hint.className = 'saved-empty-hint';
      hint.textContent = 'Brak zapisanych miejsc (zapisz z wyszukiwarki lub POI).';
      placesBar.appendChild(hint);
      return;
    }
    cachedPlaces.forEach((pl) => {
      const chip = document.createElement('div');
      chip.className = 'saved-place-chip';
      chip.innerHTML = `
        <button type="button" class="saved-place-pick" title="Ustaw jako Start lub Cel: ${escapeHtml(pl.address || pl.name)}">
          <span class="saved-place-glyph">${escapeHtml(iconGlyph(pl.icon))}</span>
          <span>${escapeHtml(pl.name)}</span>
        </button>
        <button type="button" class="saved-item-del" aria-label="Usuń miejsce" title="Usuń zapisane miejsce">&times;</button>
      `;
      chip.querySelector('.saved-place-pick')?.addEventListener('click', () => onSelectSavedPlace?.(pl));
      chip.querySelector('.saved-item-del')?.addEventListener('click', async () => {
        try { await deleteSavedPlace(pl.place_id); } catch (err) { showToast(err.message || 'Błąd usuwania miejsca'); }
      });
      placesBar.appendChild(chip);
    });
  }

  function renderRoutes() {
    if (!routesSection) return;
    const listEl = routesSection.querySelector('.saved-routes-list') || routesSection;
    listEl.innerHTML = '';
    if (!isAuthenticated()) {
      routesSection.hidden = true;
      return;
    }
    routesSection.hidden = false;
    if (!cachedRoutes.length) {
      const empty = document.createElement('div');
      empty.className = 'saved-empty-hint';
      empty.textContent = 'Brak zapisanych tras na koncie.';
      listEl.appendChild(empty);
      return;
    }
    cachedRoutes.forEach((rt) => {
      const row = document.createElement('div');
      row.className = 'saved-route-row';
      const distKm = ((Number(rt.distance_m) || 0) / 1000).toFixed(1);
      const min = Math.round((Number(rt.duration_s) || 0) / 60);
      row.innerHTML = `
        <button type="button" class="saved-route-load">
          <span class="saved-route-name">${escapeHtml(rt.name)}</span>
          <span class="saved-route-meta">${distKm} km · ${min} min · ${(rt.waypoints || []).length} pkt</span>
        </button>
        <button type="button" class="saved-item-del" aria-label="Usuń trasę" title="Usuń zapisaną trasę">&times;</button>
      `;
      row.querySelector('.saved-route-load')?.addEventListener('click', () => onLoadSavedRoute?.(rt));
      row.querySelector('.saved-item-del')?.addEventListener('click', async () => {
        try { await deleteSavedRoute(rt.route_id); } catch (err) { showToast(err.message || 'Błąd usuwania trasy'); }
      });
      listEl.appendChild(row);
    });
  }

  function renderAll() {
    if (btnSaveRoute) btnSaveRoute.hidden = !isAuthenticated();
    renderPlaces();
    renderRoutes();
  }

  btnSaveRoute?.addEventListener('click', async () => {
    if (!isAuthenticated()) {
      showToast('Zaloguj się, aby zapisać trasę.');
      return;
    }
    const { points, preferences, avoidPoints, lastRoute } = getRouteState();
    const validPts = (points || []).filter((p) => p?.place);
    if (validPts.length < 2) {
      showToast('Wyznacz co najmniej 2 punkty przed zapisaniem trasy.');
      return;
    }
    const defaultName = `${validPts[0].place.name || 'Start'} -> ${validPts[validPts.length - 1].place.name || 'Cel'}`.slice(0, 120);
    const payload = normalizeSavedRoutePayload(defaultName, validPts, preferences, avoidPoints, lastRoute);
    btnSaveRoute.disabled = true;
    try {
      await createSavedRoute(payload);
      showToast(`Zapisano trasę: ${payload.name}`);
    } catch (err) {
      showToast(err?.message || 'Nie udało się zapisać trasy.');
    } finally {
      btnSaveRoute.disabled = false;
    }
  });

  const sync = () => refreshSavedItemsCache().then(renderAll).catch(renderAll);
  events.on(EVENTS.AUTH_CHANGED, () => {
    cacheLoadedForUser = false;
    sync();
  });
  events.on(EVENTS.SAVED_ITEMS_UPDATED, renderAll);

  if (!cacheLoadedForUser && isAuthenticated()) sync();
  else renderAll();

  return { refresh: sync, render: renderAll };
}
