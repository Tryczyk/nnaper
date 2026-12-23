import { apiUrl } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { buildAirportPopup, buildPortPopup, buildStopDeparturePopup } from './live-popups.js';
import { buildSorPopup } from './live-sor-popup.js';

export function createLiveSearchController({ map, state, toggleLayer, popup, getPopupHooks }) {
  const searchInput = document.getElementById('live-center-search');
  const searchResultsEl = document.getElementById('live-center-search-results');
  let searchDebounce = null;
  let searchAborter = null;

  function abortAndClose() {
    clearTimeout(searchDebounce);
    if (searchAborter) {
      try { searchAborter.abort(); } catch {}
      searchAborter = null;
    }
    searchResultsEl?.classList.remove('open');
  }

  document.addEventListener('click', (e) => {
    if (searchResultsEl?.classList.contains('open') && !e.target.closest('.live-center-search-wrap')) {
      searchResultsEl.classList.remove('open');
    }
  });

  searchInput?.addEventListener('input', () => {
    clearTimeout(searchDebounce);
    if (searchAborter) { try { searchAborter.abort(); } catch {} searchAborter = null; }
    const q = (searchInput.value || '').trim();
    if (q.length < 2) { searchResultsEl?.classList.remove('open'); return; }
    searchDebounce = setTimeout(async () => {
      const controller = new AbortController();
      searchAborter = controller;
      try {
        const [aRes, pRes, sRes, sorRes] = await Promise.all([
          fetch(apiUrl(`/api/live/airports?q=${encodeURIComponent(q)}`), { credentials: 'same-origin', signal: controller.signal }).then((r) => (r.ok ? r.json() : null)).catch(() => null),
          fetch(apiUrl(`/api/live/ports?q=${encodeURIComponent(q)}`), { credentials: 'same-origin', signal: controller.signal }).then((r) => (r.ok ? r.json() : null)).catch(() => null),
          fetch(apiUrl(`/api/live/transit/stops?q=${encodeURIComponent(q)}`), { credentials: 'same-origin', signal: controller.signal }).then((r) => (r.ok ? r.json() : null)).catch(() => null),
          fetch(apiUrl(`/api/live/sor?q=${encodeURIComponent(q)}`), { credentials: 'same-origin', signal: controller.signal }).then((r) => (r.ok ? r.json() : null)).catch(() => null)
        ]);
        if (controller.signal.aborted || (searchInput.value || '').trim() !== q) return;
        const items = [];
        (aRes?.features || []).slice(0, 5).forEach((f) => items.push({ kind: 'Lotnisko', title: `${f.properties.name} (${f.properties.icao || f.properties.iata || ''})`, coords: f.geometry.coordinates, props: f.properties, zoom: 12, layer: 'airports' }));
        (pRes?.features || []).slice(0, 4).forEach((f) => items.push({ kind: 'Port', title: `${f.properties.name} (${f.properties.country || ''})`, coords: f.geometry.coordinates, props: f.properties, zoom: 12, layer: 'ports' }));
        (sRes?.features || []).slice(0, 6).forEach((f) => items.push({ kind: f.properties.is_rail ? 'PKP' : 'Przystanek', title: `${f.properties.name} · ${f.properties.city || ''}`, coords: f.geometry.coordinates, props: f.properties, zoom: f.properties.is_rail ? 13 : 15, layer: 'stops' }));
        (sorRes?.features || []).slice(0, 5).forEach((f) => items.push({ kind: 'SOR', title: `${f.properties.name} · ${f.properties.city || ''}`, coords: f.geometry.coordinates, props: f.properties, zoom: 13, layer: 'sor' }));

        if (!searchResultsEl) return;
        searchResultsEl.innerHTML = '';
        if (items.length === 0) {
          searchResultsEl.innerHTML = '<div class="led-empty">Brak wyników (włącz warstwę Kolej/Komunikacja, aby załadować lokalne przystanki).</div>';
        } else {
          items.forEach((it) => {
            const btn = document.createElement('button');
            btn.type = 'button'; btn.className = 'live-search-item';
            const lbl = document.createElement('span'); lbl.textContent = it.title;
            const badge = document.createElement('span'); badge.className = 'live-search-kind'; badge.textContent = it.kind;
            btn.append(lbl, badge);
            btn.addEventListener('click', () => {
              if (!state[it.layer]) toggleLayer(it.layer, true);
              map.flyTo({ center: it.coords, zoom: it.zoom, duration: 750 });
              searchResultsEl.classList.remove('open');
              let dom = null;
              if (it.layer === 'stops') dom = buildStopDeparturePopup(it.props, it.coords, getPopupHooks());
              else if (it.layer === 'airports') dom = buildAirportPopup(it.props, it.coords);
              else if (it.layer === 'ports') dom = buildPortPopup(it.props, it.coords);
              else if (it.layer === 'sor') dom = buildSorPopup(it.props);
              if (dom) { events.emit(EVENTS.MAP_POPUP_OPENED, 'live'); popup.setLngLat(it.coords).setDOMContent(dom).addTo(map); }
            });
            searchResultsEl.appendChild(btn);
          });
        }
        searchResultsEl.classList.add('open');
      } catch {}
    }, 320);
  });

  return {
    isOpen: () => Boolean(searchResultsEl?.classList.contains('open')),
    close: () => searchResultsEl?.classList.remove('open'),
    abortAndClose
  };
}
