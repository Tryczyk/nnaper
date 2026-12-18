import { copyTextToClipboard, showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { readJSON } from '../../core/storage.js';
import { buildGoogleMapsRouteUrl } from './google-maps-url.js';
import {
  assignPointColor,
  buildPlannedRouteGpx,
  inlineRoutePlaceLabel,
  normalizePointTypes
} from './route-geometry.js';

export function bindRouteContextAndExport({
  map,
  routePlannerPanel,
  routePlannerStats,
  inlineContextMenu,
  mapContextMenu,
  routeGoogleOutput,
  routeGoogleUrl,
  btnRouteGoogleMaps,
  btnCopyGoogleUrl,
  routeGoogleFeedback,
  btnRouteImportClipboard,
  colorSeqRef,
  getPoints,
  getLastCalculatedRoute,
  avoidControls,
  geocoder,
  renderInlineRouteMarkers,
  scheduleInlineRouteCalculation,
  openInlineRoutePlannerFromStart,
  openEmptyRoutePlanner,
  closeInlineRoutePlanner,
  loadRouteFromGoogleMapsUrl,
  setImportFeedback,
  getPlannedRouteData
}) {
  let inlineContextLocation = null;
  let mapContextLocation = null;
  let googleFeedbackTimer = null;

  if (inlineContextMenu) {
    const addBtn = (id, text, cls, onClick) => {
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.id = id;
      if (cls) btn.className = cls;
      btn.textContent = text;
      btn.addEventListener('click', onClick);
      inlineContextMenu.appendChild(btn);
    };
    addBtn('inline-context-avoid', 'Dodaj punkt unikania tutaj', 'context-btn-danger', () => {
      if (!inlineContextLocation) return;
      const loc = inlineContextLocation;
      inlineContextLocation = null;
      inlineContextMenu.classList.remove('active');
      avoidControls.addAvoidPoint(loc.lon, loc.lat, 300);
    });
    addBtn('inline-context-copy-coords', 'Kopiuj koordynaty', '', () => {
      inlineContextMenu.classList.remove('active');
      if (!inlineContextLocation) return;
      const coords = `${inlineContextLocation.lat.toFixed(6)}, ${inlineContextLocation.lon.toFixed(6)}`;
      inlineContextLocation = null;
      copyTextToClipboard(coords).then(() => showToast(`Skopiowano koordynaty: ${coords}`)).catch(() => {});
    });
    addBtn('inline-context-street-view', 'Otwórz w Street View', '', () => {
      inlineContextMenu.classList.remove('active');
      if (!inlineContextLocation) return;
      const { lat, lon } = inlineContextLocation;
      inlineContextLocation = null;
      window.open(`https://www.google.com/maps/@?api=1&map_action=pano&viewpoint=${lat.toFixed(6)},${lon.toFixed(6)}`, '_blank', 'noopener,noreferrer');
    });
    inlineContextMenu.addEventListener('click', (e) => e.stopPropagation());
  }

  mapContextMenu?.addEventListener('click', (e) => e.stopPropagation());
  map.on('contextmenu', (e) => {
    e.preventDefault();
    e.originalEvent?.preventDefault();
    if (routePlannerPanel?.classList.contains('active') && inlineContextMenu) {
      inlineContextLocation = { lon: e.lngLat.lng, lat: e.lngLat.lat };
      inlineContextMenu.style.left = `${Math.max(8, Math.min(e.point.x, window.innerWidth - 210))}px`;
      inlineContextMenu.style.top = `${Math.max(8, Math.min(e.point.y, window.innerHeight - 120))}px`;
      inlineContextMenu.classList.add('active');
      return;
    }
    if (mapContextMenu) {
      mapContextLocation = { lon: e.lngLat.lng, lat: e.lngLat.lat };
      mapContextMenu.style.left = `${Math.max(8, Math.min(e.point.x, window.innerWidth - 250))}px`;
      mapContextMenu.style.top = `${Math.max(8, Math.min(e.point.y, window.innerHeight - 100))}px`;
      mapContextMenu.classList.add('active');
    }
  });

  document.getElementById('inline-context-stop')?.addEventListener('click', () => {
    if (!inlineContextLocation) return;
    const loc = inlineContextLocation;
    inlineContextLocation = null;
    inlineContextMenu?.classList.remove('active');
    const pts = getPoints();
    const place = { name: 'Pobieranie adresu...', display_name: `${loc.lat.toFixed(5)}, ${loc.lon.toFixed(5)}`, lon: loc.lon, lat: loc.lat };
    const emptyPoint = pts.find((p) => !p.place);
    let targetPoint;
    if (emptyPoint) {
      emptyPoint.place = place;
      targetPoint = emptyPoint;
    } else {
      targetPoint = { type: 'destination', place };
      assignPointColor(targetPoint, pts[pts.length - 1], null, colorSeqRef);
      pts.push(targetPoint);
    }
    normalizePointTypes(pts);
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();
    geocoder.reverseGeocodeInlinePoint(targetPoint);
  });

  document.getElementById('map-context-route')?.addEventListener('click', () => {
    mapContextMenu?.classList.remove('active');
    if (!mapContextLocation) return;
    const loc = mapContextLocation;
    mapContextLocation = null;
    const pt = openInlineRoutePlannerFromStart({ lon: loc.lon, lat: loc.lat, name: 'Pobieranie adresu...', display_name: `${loc.lat.toFixed(5)}, ${loc.lon.toFixed(5)}` });
    geocoder.reverseGeocodeInlinePoint(pt);
  });

  document.getElementById('map-context-copy-coords')?.addEventListener('click', () => {
    mapContextMenu?.classList.remove('active');
    if (!mapContextLocation) return;
    const coords = `${mapContextLocation.lat.toFixed(6)}, ${mapContextLocation.lon.toFixed(6)}`;
    mapContextLocation = null;
    copyTextToClipboard(coords).then(() => showToast(`Skopiowano koordynaty: ${coords}`)).catch(() => {});
  });

  document.getElementById('map-context-street-view')?.addEventListener('click', () => {
    mapContextMenu?.classList.remove('active');
    if (!mapContextLocation) return;
    const { lat, lon } = mapContextLocation;
    mapContextLocation = null;
    window.open(`https://www.google.com/maps/@?api=1&map_action=pano&viewpoint=${lat.toFixed(6)},${lon.toFixed(6)}`, '_blank', 'noopener,noreferrer');
  });

  document.getElementById('btn-route-back-to-location')?.addEventListener('click', () => {
    closeInlineRoutePlanner();
    const place = readJSON('nnaper-route-destination', null);
    if (place) events.emit(EVENTS.PLACE_DETAILS_SHOW, place);
  });
  document.getElementById('btn-toggle-route-planner')?.addEventListener('click', (e) => { e.stopPropagation(); closeInlineRoutePlanner(); });
  document.getElementById('btn-search-open-planner')?.addEventListener('click', (e) => {
    e.stopPropagation();
    if (routePlannerPanel?.classList.contains('active')) closeInlineRoutePlanner();
    else openEmptyRoutePlanner();
  });

  const resolveGoogleUrl = () => {
    let sourcePlaces = getPoints().map((p) => p?.place).filter(Boolean);
    const lastRoute = getLastCalculatedRoute();
    if (sourcePlaces.length < 2 && Array.isArray(lastRoute?.points)) sourcePlaces = lastRoute.points;
    return buildGoogleMapsRouteUrl(sourcePlaces);
  };

  btnRouteGoogleMaps?.addEventListener('click', () => {
    if (getLastCalculatedRoute()?.isAuto) {
      if (routePlannerStats) routePlannerStats.textContent = 'Trasa automatyczna jest zoptymalizowana pod eksport GPX (1:1). Użyj przycisku "Pobierz GPX (1:1)".';
      return;
    }
    const url = resolveGoogleUrl();
    if (!url) {
      if (routePlannerStats) routePlannerStats.textContent = 'Wybierz co najmniej 2 punkty trasy z prawidłowymi współrzędnymi.';
      return;
    }
    window.open(url, '_blank', 'noopener,noreferrer');
  });

  btnCopyGoogleUrl?.addEventListener('click', () => {
    const url = (routeGoogleOutput?.style.display !== 'none' && routeGoogleUrl?.value) || resolveGoogleUrl();
    if (!url) return;
    copyTextToClipboard(url).then(() => {
      if (routeGoogleFeedback) {
        clearTimeout(googleFeedbackTimer);
        routeGoogleFeedback.textContent = 'Skopiowano link do schowka!';
        googleFeedbackTimer = setTimeout(() => { routeGoogleFeedback.textContent = ''; }, 4000);
      }
    }).catch(() => {});
  });

  btnRouteImportClipboard?.addEventListener('click', async () => {
    let text = '';
    try { text = navigator.clipboard?.readText ? await navigator.clipboard.readText() : window.prompt('Wklej link do trasy Google Maps:') || ''; }
    catch { text = window.prompt('Wklej link do trasy Google Maps:') || ''; }
    if (!text.trim()) { setImportFeedback('Schowek jest pusty. Skopiuj link do trasy w Google Maps.', true); return; }
    loadRouteFromGoogleMapsUrl(text.trim());
  });

  document.getElementById('btn-route-download-gpx')?.addEventListener('click', () => {
    const data = getPlannedRouteData();
    if (!data) { if (routePlannerStats) routePlannerStats.textContent = 'Zaplanuj najpierw trasę, aby pobrać plik GPX.'; return; }
    const gpx = buildPlannedRouteGpx(data);
    const url = URL.createObjectURL(new Blob([gpx], { type: 'application/gpx+xml;charset=utf-8' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = `trasa-nnaper-${Math.round(data.distanceKm)}km.gpx`;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    setTimeout(() => URL.revokeObjectURL(url), 2000);
  });

  document.addEventListener('click', (e) => {
    if (inlineContextMenu && !inlineContextMenu.contains(e.target)) inlineContextMenu.classList.remove('active');
    if (mapContextMenu && !mapContextMenu.contains(e.target)) mapContextMenu.classList.remove('active');
    if (!e.target.closest('.route-point-row')) {
      document.getElementById('route-planner-stops')?.querySelectorAll('.route-point-suggestions').forEach((box) => { box.innerHTML = ''; });
    }
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && routePlannerPanel?.classList.contains('active')) closeInlineRoutePlanner();
  });
  window.addEventListener('paste', (e) => {
    if (!routePlannerPanel?.classList.contains('active')) return;
    const tag = e.target?.tagName?.toLowerCase();
    if (tag === 'input' || tag === 'textarea') return;
    const pasted = e.clipboardData?.getData('text');
    if (pasted && (pasted.includes('google.') || pasted.includes('/dir/'))) {
      e.preventDefault();
      loadRouteFromGoogleMapsUrl(pasted.trim());
    }
  });

  // Expose helper for label resolution symmetry if needed
  void inlineRoutePlaceLabel;
}
