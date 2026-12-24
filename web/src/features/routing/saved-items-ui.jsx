import { useState } from 'react';
import { setModalOpen, showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { renderInto } from '../../core/react-root.jsx';
import { isAuthenticated } from '../auth/session.js';
import {
  createSavedPlace,
  createSavedRoute,
  deleteSavedPlace,
  deleteSavedRoute,
  getCachedSavedPlaces,
  getCachedSavedRoutes,
  ICON_PRESETS,
  iconGlyph,
  isSavedItemsCacheLoaded,
  normalizeSavedRoutePayload,
  refreshSavedItemsCache
} from './saved-items.js';

function SavePlaceDialog({ place, lat, lon, onClose }) {
  const [preset, setPreset] = useState({ id: 'pin', label: '' });
  const [name, setName] = useState(String(place.name || place.display_name || 'Zapisane miejsce').slice(0, 120));
  const [feedback, setFeedback] = useState('');
  const [saving, setSaving] = useState(false);

  const pickPreset = (pr) => {
    setPreset(pr);
    if (pr.id === 'home' || pr.id === 'work') setName(pr.label);
  };

  const submit = async (e) => {
    e.preventDefault();
    const cleanName = name.trim();
    if (!cleanName) return;
    setSaving(true);
    setFeedback('Zapisywanie...');
    try {
      await createSavedPlace({
        name: cleanName,
        label: preset.label || cleanName,
        icon: preset.id,
        address: String(place.display_name || place.address || '').slice(0, 255),
        lat,
        lon
      });
      onClose();
      showToast(`Zapisano miejsce: ${cleanName}`);
    } catch (err) {
      setFeedback(err?.message || 'Nie udało się zapisać miejsca.');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="export-modal save-place-modal-card" role="dialog" aria-modal="true" aria-labelledby="save-place-title">
      <div className="settings-modal-header">
        <h3 id="save-place-title" className="settings-modal-title">Zapisz ulubione miejsce</h3>
        <button type="button" id="btn-close-save-place" className="export-close-btn" aria-label="Zamknij" onClick={onClose}>&times;</button>
      </div>
      <form id="save-place-form" className="save-place-form" onSubmit={submit}>
        <div id="save-place-presets" className="save-place-presets">
          {ICON_PRESETS.map((pr) => (
            <button type="button" key={pr.id} className={`saved-preset-chip ${preset.id === pr.id ? 'active' : ''}`} onClick={() => pickPreset(pr)}>
              {pr.label}
            </button>
          ))}
        </div>
        <label className="settings-field-label">
          <span>Nazwa własna</span>
          <input type="text" id="inp-save-place-name" className="settings-dark-input" maxLength={120} required value={name} onChange={(e) => setName(e.target.value)} />
        </label>
        <div className="settings-actions-row">
          <span id="save-place-feedback" className="settings-save-feedback">{feedback}</span>
          <button type="submit" id="btn-confirm-save-place" className="export-btn-primary settings-save-btn" disabled={saving}>Zapisz miejsce</button>
        </div>
      </form>
    </div>
  );
}

let savePlaceOpenings = 0;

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
    document.body.appendChild(modal);
  }
  const close = () => setModalOpen(modal, false);
  modal.onclick = (e) => { if (e.target === modal) close(); };

  // Nowy klucz = świeży stan formularza przy każdym otwarciu.
  savePlaceOpenings += 1;
  renderInto(modal, <SavePlaceDialog key={savePlaceOpenings} place={place} lat={lat} lon={lon} onClose={close} />);
  setModalOpen(modal, true);
  modal.querySelector('#inp-save-place-name').focus();
}

function SavedPlaces({ places, onSelect }) {
  if (!places.length) {
    return <span className="saved-empty-hint">Brak zapisanych miejsc (zapisz z wyszukiwarki lub POI).</span>;
  }
  const remove = async (pl) => {
    try { await deleteSavedPlace(pl.place_id); } catch (err) { showToast(err.message || 'Błąd usuwania miejsca'); }
  };
  return places.map((pl) => (
    <div className="saved-place-chip" key={pl.place_id}>
      <button type="button" className="saved-place-pick" title={`Ustaw jako Start lub Cel: ${pl.address || pl.name}`} onClick={() => onSelect?.(pl)}>
        <span className="saved-place-glyph">{iconGlyph(pl.icon)}</span>
        <span>{pl.name}</span>
      </button>
      <button type="button" className="saved-item-del" aria-label="Usuń miejsce" title="Usuń zapisane miejsce" onClick={() => remove(pl)}>&times;</button>
    </div>
  ));
}

function SavedRoutes({ routes, onLoad }) {
  if (!routes.length) return <div className="saved-empty-hint">Brak zapisanych tras na koncie.</div>;
  const remove = async (rt) => {
    try { await deleteSavedRoute(rt.route_id); } catch (err) { showToast(err.message || 'Błąd usuwania trasy'); }
  };
  return routes.map((rt) => {
    const distKm = ((Number(rt.distance_m) || 0) / 1000).toFixed(1);
    const min = Math.round((Number(rt.duration_s) || 0) / 60);
    return (
      <div className="saved-route-row" key={rt.route_id}>
        <button type="button" className="saved-route-load" onClick={() => onLoad?.(rt)}>
          <span className="saved-route-name">{rt.name}</span>
          <span className="saved-route-meta">{`${distKm} km · ${min} min · ${(rt.waypoints || []).length} pkt`}</span>
        </button>
        <button type="button" className="saved-item-del" aria-label="Usuń trasę" title="Usuń zapisaną trasę" onClick={() => remove(rt)}>&times;</button>
      </div>
    );
  });
}

export function mountSavedItemsPlannerUI({
  placesBar,
  routesSection,
  btnSaveRoute,
  getRouteState,
  onSelectSavedPlace,
  onLoadSavedRoute
}) {
  const routesList = routesSection?.querySelector('.saved-routes-list') || routesSection;

  function renderAll() {
    const authed = isAuthenticated();
    if (btnSaveRoute) btnSaveRoute.hidden = !authed;
    if (placesBar) placesBar.hidden = !authed;
    if (routesSection) routesSection.hidden = !authed;
    renderInto(placesBar, authed ? <SavedPlaces places={getCachedSavedPlaces()} onSelect={onSelectSavedPlace} /> : null);
    renderInto(routesList, authed ? <SavedRoutes routes={getCachedSavedRoutes()} onLoad={onLoadSavedRoute} /> : null);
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
  events.on(EVENTS.AUTH_CHANGED, sync);
  events.on(EVENTS.SAVED_ITEMS_UPDATED, renderAll);

  if (!isSavedItemsCacheLoaded() && isAuthenticated()) sync();
  else renderAll();

  return { refresh: sync, render: renderAll };
}
