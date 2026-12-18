import maplibregl from 'maplibre-gl';
import { apiJson, apiUrl } from '../../core/api.js';
import { getOsrmUrl, getPhotonBbox, getPhotonSearchLimit, getPhotonUrl } from '../../core/config.js';
import { copyTextToClipboard, escapeHtml, showToast } from '../../core/dom.js';
import { bindVerticalItemDrag } from '../../core/drag-drop.js';
import { events, EVENTS } from '../../core/events.js';
import { createBoundedMap, escapeXml } from '../../core/geo.js';
import { readJSON, removeKey, writeJSON } from '../../core/storage.js';
import { getActiveProfileId, getCurrentUser } from '../auth/session.js';
import { computeTripFuelEstimate } from '../live/live-helpers.js';
import { buildGoogleMapsRouteUrl, parseGoogleMapsRouteUrl } from './google-maps-url.js';

const ROUTE_SEGMENT_COLORS = [
  '#0284c7', '#f97316', '#10b981', '#ec4899', '#8b5cf6',
  '#eab308', '#06b6d4', '#ef4444', '#84cc16', '#d946ef',
  '#3b82f6', '#f59e0b', '#14b8a6', '#fb7185', '#22c55e',
  '#a855f7', '#0ea5e9', '#e11d48', '#16a34a', '#fdba74'
];

const AVERSION_SLIDERS_CONFIG = [
  { rngId: 'rng-av-traversed', prefKey: 'aversion_traversed', boolKey: 'avoid_traversed' },
  { rngId: 'rng-av-highways', prefKey: 'aversion_highways', boolKey: 'avoid_highways' },
  { rngId: 'rng-av-slow', prefKey: 'aversion_below_speed', boolKey: 'avoid_below_speed' },
  { rngId: 'rng-av-fast', prefKey: 'aversion_above_speed', boolKey: 'avoid_above_speed' },
  { rngId: 'rng-av-bumps', prefKey: 'aversion_speed_bumps' },
  { rngId: 'rng-av-signals', prefKey: 'aversion_traffic_signals' },
  { rngId: 'rng-av-inter', prefKey: 'aversion_intersections' },
  { rngId: 'rng-av-cross', prefKey: 'aversion_crossings' },
  { rngId: 'rng-av-round', prefKey: 'aversion_roundabouts' }
];

function createCirclePolygon(lon, lat, radiusM, steps = 36) {
  const coords = [];
  const cosLat = Math.max(0.2, Math.cos((lat * Math.PI) / 180));
  for (let i = 0; i <= steps; i++) {
    const angle = (i / steps) * 2 * Math.PI;
    coords.push([
      lon + (Math.cos(angle) * radiusM) / (111320 * cosLat),
      lat + (Math.sin(angle) * radiusM) / 111320
    ]);
  }
  return coords;
}

function inlineRoutePlaceLabel(place) {
  if (!place) return 'Nieznane miejsce';
  if (place.display_name) return place.display_name;
  const street = place.street || place.road || place.pedestrian;
  const num = place.housenumber || place.house_number;
  const streetAddr = street ? `${street}${num ? ` ${num}` : ''}` : '';
  return [streetAddr, place.city || place.town || place.village, place.state, place.country].filter(Boolean).join(', ') || place.name || 'Nieznane miejsce';
}

export function initRouteManager(map, { locateUserOnMap } = {}) {
  const routePlannerPanel = document.getElementById('route-planner-panel');
  const routeStartSuggestions = document.getElementById('route-start-suggestions');
  const routePlannerStops = document.getElementById('route-planner-stops');
  const routePlannerStats = document.getElementById('route-planner-stats');
  const routePlannerHint = document.getElementById('route-planner-hint');
  const btnRouteStartNav = document.getElementById('btn-route-start-nav');
  const btnRouteSimNav = document.getElementById('btn-route-sim-nav');
  const btnRouteGoogleMaps = document.getElementById('btn-route-google-maps');
  const routeGoogleOutput = document.getElementById('route-google-output');
  const routeGoogleUrl = document.getElementById('route-google-url');
  const btnCopyGoogleUrl = document.getElementById('btn-copy-google-url');
  const btnOpenGoogleUrl = document.getElementById('btn-open-google-url');
  const routeGoogleFeedback = document.getElementById('route-google-feedback');
  const btnRouteImportClipboard = document.getElementById('btn-route-import-clipboard');
  const routeImportFeedback = document.getElementById('route-import-feedback');
  const inlineContextMenu = document.getElementById('inline-route-context-menu');
  const mapContextMenu = document.getElementById('map-context-menu');

  if (inlineContextMenu) document.body.appendChild(inlineContextMenu);
  if (mapContextMenu) document.body.appendChild(mapContextMenu);

  const searchCache = createBoundedMap(200);
  const reverseGeocodeCache = createBoundedMap(200);

  let inlineRouteState = { points: [], mode: null };
  let lastCalculatedPlannedRoute = null;
  let routeMarkers = [];
  let avoidMarkers = [];
  let activeSegmentCount = 0;
  let inlineContextLocation = null;
  let mapContextLocation = null;
  let routeStartRequestId = 0;
  let routeStartAbortController = null;
  let inlineSearchDebounceTimer = null;
  let inlineRouteCalculationTimer = null;
  let inlineRouteCalculationId = 0;
  let googleFeedbackTimer = null;
  let importFeedbackTimer = null;
  let inlinePointColorSequence = 0;

  let routeAvoidPoints = [];
  let pickingAvoidPointOnMap = false;
  const routePreferences = {
    aversion_traversed: 0,
    aversion_highways: 0,
    aversion_below_speed: 0,
    avoid_below_speed_kmh: 50,
    avoid_below_speed: false,
    aversion_above_speed: 0,
    avoid_above_speed_kmh: 90,
    avoid_above_speed: false,
    aversion_speed_bumps: 0,
    aversion_intersections: 0,
    aversion_crossings: 0,
    aversion_roundabouts: 0,
    aversion_traffic_signals: 0,
    avoid_traversed: false,
    avoid_highways: false
  };
  const autoRouteConfig = {
    enabled: false,
    target_km: 25,
    target_minutes: 35,
    return_to_start: true
  };

  function getNextAvailablePointColor(prevColor = null, nextColor = null) {
    for (let i = 0; i < ROUTE_SEGMENT_COLORS.length; i++) {
      const candidate = ROUTE_SEGMENT_COLORS[inlinePointColorSequence % ROUTE_SEGMENT_COLORS.length];
      inlinePointColorSequence++;
      if (candidate !== prevColor && candidate !== nextColor) return candidate;
    }
    return ROUTE_SEGMENT_COLORS[0];
  }

  function assignPointColor(point, prevPoint = null, nextPoint = null) {
    if (!point) return ROUTE_SEGMENT_COLORS[0];
    if (point.color) return point.color;
    point.color = getNextAvailablePointColor(prevPoint?.color || null, nextPoint?.color || null);
    return point.color;
  }

  function normalizePointTypes() {
    inlineRouteState.points.forEach((entry, idx) => {
      entry.type = idx === 0 ? 'start' : idx === inlineRouteState.points.length - 1 ? 'destination' : 'stop';
    });
  }

  function clearInlineRouteMarkers() {
    routeMarkers.forEach((m) => { try { m.remove(); } catch {} });
    routeMarkers = [];
  }

  function syncNavButtonsState() {
    const ready = Boolean(lastCalculatedPlannedRoute?.coordinates?.length >= 2);
    if (btnRouteStartNav) btnRouteStartNav.disabled = !ready;
    if (btnRouteSimNav) btnRouteSimNav.disabled = !ready;
  }

  function clearInlineRouteLayer() {
    for (let i = 0; i < activeSegmentCount; i++) {
      const layerId = `inline-planned-route-${i}`;
      const casingId = `inline-planned-route-casing-${i}`;
      const sourceId = `inline-planned-route-source-${i}`;
      if (map.getLayer(layerId)) map.removeLayer(layerId);
      if (map.getLayer(casingId)) map.removeLayer(casingId);
      if (map.getSource(sourceId)) map.removeSource(sourceId);
    }
    activeSegmentCount = 0;
  }

  function bringInlineRouteLayersToFront() {
    for (let i = 0; i < activeSegmentCount; i++) {
      const casingId = `inline-planned-route-casing-${i}`;
      const layerId = `inline-planned-route-${i}`;
      if (map.getLayer(casingId)) map.moveLayer(casingId);
      if (map.getLayer(layerId)) map.moveLayer(layerId);
    }
  }

  function clearAvoidMarkersAndZones() {
    avoidMarkers.forEach((m) => { try { m.remove(); } catch {} });
    avoidMarkers = [];
    if (map.getLayer('inline-avoid-zones-fill')) map.removeLayer('inline-avoid-zones-fill');
    if (map.getLayer('inline-avoid-zones-line')) map.removeLayer('inline-avoid-zones-line');
    if (map.getSource('inline-avoid-zones-src')) map.removeSource('inline-avoid-zones-src');
  }

  function renderAvoidZonesOnMap() {
    clearAvoidMarkersAndZones();
    if (!routeAvoidPoints.length) return;

    const features = routeAvoidPoints.map((ap, idx) => ({
      type: 'Feature',
      geometry: { type: 'Polygon', coordinates: [createCirclePolygon(ap.lon, ap.lat, ap.radius_m || 300)] },
      properties: { idx }
    }));

    map.addSource('inline-avoid-zones-src', {
      type: 'geojson',
      data: { type: 'FeatureCollection', features }
    });
    map.addLayer({
      id: 'inline-avoid-zones-fill',
      type: 'fill',
      source: 'inline-avoid-zones-src',
      paint: { 'fill-color': '#ef4444', 'fill-opacity': 0.22 }
    });
    map.addLayer({
      id: 'inline-avoid-zones-line',
      type: 'line',
      source: 'inline-avoid-zones-src',
      paint: { 'line-color': '#ef4444', 'line-width': 2, 'line-dasharray': [2, 2] }
    });

    routeAvoidPoints.forEach((ap, idx) => {
      const el = document.createElement('div');
      el.className = 'inline-avoid-marker';
      el.innerHTML = '<span class="inline-avoid-marker-bar"></span>';
      el.title = `Punkt unikania #${idx + 1} (promień ${ap.radius_m || 300}m) - przeciągnij aby przesunąć`;

      const marker = new maplibregl.Marker({ element: el, draggable: true })
        .setLngLat([ap.lon, ap.lat])
        .addTo(map);
      marker.on('dragend', () => {
        const ll = marker.getLngLat();
        ap.lon = ll.lng;
        ap.lat = ll.lat;
        renderAvoidZonesOnMap();
        renderAvoidPointsUI();
        scheduleInlineRouteCalculation();
      });
      avoidMarkers.push(marker);
    });
  }

  function addAvoidPoint(lon, lat, radiusM = 300) {
    routeAvoidPoints.push({ lon: Number(lon), lat: Number(lat), radius_m: Number(radiusM) || 300 });
    renderAvoidZonesOnMap();
    renderAvoidPointsUI();
    scheduleInlineRouteCalculation();
  }

  function getGoogleMapsUrl() {
    let sourcePlaces = inlineRouteState.points.map((p) => p?.place).filter(Boolean);
    if (sourcePlaces.length < 2 && Array.isArray(lastCalculatedPlannedRoute?.points)) {
      sourcePlaces = lastCalculatedPlannedRoute.points;
    }
    return buildGoogleMapsRouteUrl(sourcePlaces);
  }

  function updateGoogleMapsOutputIfVisible() {
    if (!routeGoogleOutput || routeGoogleOutput.style.display === 'none') return;
    const url = getGoogleMapsUrl();
    if (routeGoogleUrl) routeGoogleUrl.value = url || '';
    if (btnOpenGoogleUrl) {
      if (url) btnOpenGoogleUrl.href = url;
      else btnOpenGoogleUrl.removeAttribute('href');
    }
  }

  async function fetchInlineGeocodeFeatures(query, signal) {
    if (searchCache.has(query)) return searchCache.get(query);
    const limit = getPhotonSearchLimit();
    const bbox = getPhotonBbox();
    const bboxParam = bbox ? `&bbox=${encodeURIComponent(bbox)}` : '';
    const primaryUrl = `${getPhotonUrl()}/api/?q=${encodeURIComponent(query)}&limit=${limit}${bboxParam}`;
    let response;
    try {
      response = await fetch(primaryUrl, { signal });
    } catch (err) {
      if (err.name === 'AbortError') throw err;
      const localUrl = `${apiUrl('/api/geocode')}/api/?q=${encodeURIComponent(query)}&limit=${limit}${bboxParam}`;
      if (primaryUrl !== localUrl) response = await fetch(localUrl, { signal });
      else throw err;
    }
    if (!response?.ok) throw new Error(`Geocoder returned ${response ? response.status : 'error'}`);
    const data = await response.json();
    const features = Array.isArray(data.features) ? data.features : [];
    searchCache.set(query, features);
    return features;
  }

  async function fetchReverseGeocode(place, timeoutMs = 3000) {
    if (!place || !Number.isFinite(Number(place.lon)) || !Number.isFinite(Number(place.lat))) return null;
    const cacheKey = `${Number(place.lat).toFixed(4)},${Number(place.lon).toFixed(4)}`;
    if (reverseGeocodeCache.has(cacheKey)) return reverseGeocodeCache.get(cacheKey);

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    try {
      const response = await fetch(
        `${getPhotonUrl()}/reverse?lon=${encodeURIComponent(place.lon)}&lat=${encodeURIComponent(place.lat)}`,
        { signal: controller.signal }
      );
      clearTimeout(timer);
      if (!response.ok) return null;
      const data = await response.json();
      const props = data.features?.[0]?.properties;
      if (props) {
        const label = inlineRoutePlaceLabel(props);
        const updated = {
          ...place,
          ...props,
          display_name: label,
          name: label,
          address: {
            road: props.street,
            house_number: props.housenumber,
            city: props.city || props.town || props.village,
            state: props.state,
            country: props.country,
            postcode: props.postcode
          }
        };
        reverseGeocodeCache.set(cacheKey, updated);
        return updated;
      }
    } catch {
      clearTimeout(timer);
    }
    return null;
  }

  async function reverseGeocodeInlinePoint(pointObj) {
    if (!pointObj?.place) return;
    const place = pointObj.place;
    try {
      const updated = await fetchReverseGeocode(place, 3000);
      if (updated) Object.assign(place, updated);
      else if (!place.display_name || place.display_name === 'Pobieranie adresu...') {
        place.display_name = `${Number(place.lat).toFixed(5)}, ${Number(place.lon).toFixed(5)}`;
        place.name = place.display_name;
      }
    } catch {
      place.display_name = `${Number(place.lat).toFixed(5)}, ${Number(place.lon).toFixed(5)}`;
      place.name = place.display_name;
    }

    // Update only the specific stop's input field (preserves focus on any other stop input!)
    const idx = inlineRouteState.points.indexOf(pointObj);
    if (idx !== -1 && routePlannerStops) {
      const input = routePlannerStops.querySelector(`[data-point-index="${idx}"] input.route-field`);
      if (input && document.activeElement !== input) {
        input.value = inlineRoutePlaceLabel(place);
      }
    }
  }

  function renderMapMarkersOnly() {
    clearInlineRouteMarkers();
    inlineRouteState.points.filter((p) => p?.place).forEach((point) => {
      const { place, type } = point;
      const color = assignPointColor(point);
      const marker = new maplibregl.Marker({ color })
        .setLngLat([Number(place.lon), Number(place.lat)])
        .addTo(map);
      const el = marker.getElement();
      el.classList.add('inline-route-marker', `inline-route-marker-${type}`);
      el.title = type === 'start' ? 'Start' : type === 'destination' ? 'Cel' : 'Punkt trasy';
      routeMarkers.push(marker);
    });
  }

  function parseInlinePhotonFeature(feature) {
    const props = feature?.properties || {};
    const coords = feature?.geometry?.coordinates;
    if (!Array.isArray(coords) || coords.length < 2) return null;
    return { ...props, display_name: inlineRoutePlaceLabel(props), lon: coords[0], lat: coords[1] };
  }

  function selectInlinePlace(point, place, input, suggestions) {
    point.place = place;
    input.value = place.display_name;
    suggestions.innerHTML = '';
    input._searchResults = [];
    input._highlightedIndex = -1;
    if (routePlannerHint) routePlannerHint.textContent = 'Punkt wybrany.';
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();

    const nextEmptyIdx = inlineRouteState.points.findIndex((p) => !p.place);
    if (nextEmptyIdx !== -1 && routePlannerStops) {
      const nextInput = routePlannerStops.querySelector(`[data-point-index="${nextEmptyIdx}"] input`);
      if (nextInput && nextInput !== input) nextInput.focus();
    }
  }

  function updateInlineSuggestionsHighlight(suggestions, highlightedIndex) {
    Array.from(suggestions.children).forEach((el, idx) => el.classList.toggle('active', idx === highlightedIndex));
  }

  function renderInlineSearchSuggestions(features, input, point, suggestions, requestId) {
    if (requestId !== routeStartRequestId) return;
    suggestions.innerHTML = '';
    const places = (Array.isArray(features) ? features : []).map(parseInlinePhotonFeature).filter(Boolean).slice(0, 6);
    input._searchResults = places;
    input._highlightedIndex = -1;

    places.forEach((place, index) => {
      const item = document.createElement('div');
      item.className = 'route-start-suggestion';
      item.textContent = place.display_name;
      item.addEventListener('mousedown', (e) => {
        e.preventDefault();
        e.stopPropagation();
        selectInlinePlace(point, place, input, suggestions);
      });
      item.addEventListener('mouseenter', () => {
        input._highlightedIndex = index;
        updateInlineSuggestionsHighlight(suggestions, index);
      });
      suggestions.appendChild(item);
    });
    if (routePlannerHint) {
      routePlannerHint.textContent = places.length ? 'Wybierz podpowiedź z listy lub naciśnij Enter.' : 'Nie znaleziono adresu.';
    }
  }

  function setupRouteInputEvents(input, point, suggestions) {
    input._searchResults = [];
    input._highlightedIndex = -1;

    input.addEventListener('input', () => {
      clearTimeout(inlineSearchDebounceTimer);
      const query = input.value.trim();
      const requestId = ++routeStartRequestId;
      if (routeStartAbortController) routeStartAbortController.abort();
      suggestions.innerHTML = '';
      input._searchResults = [];
      input._highlightedIndex = -1;

      if (!query) {
        point.place = null;
        if (routePlannerHint) routePlannerHint.textContent = 'Wpisz miejsce startu.';
        renderMapMarkersOnly();
        scheduleInlineRouteCalculation();
        return;
      }

      if (routePlannerHint) routePlannerHint.textContent = 'Wyszukiwanie...';
      inlineSearchDebounceTimer = setTimeout(async () => {
        routeStartAbortController = new AbortController();
        const timer = setTimeout(() => routeStartAbortController.abort(), 4000);
        try {
          const features = await fetchInlineGeocodeFeatures(query, routeStartAbortController.signal);
          clearTimeout(timer);
          if (requestId !== routeStartRequestId) return;
          renderInlineSearchSuggestions(features, input, point, suggestions, requestId);
        } catch (err) {
          clearTimeout(timer);
          if (err.name === 'AbortError' && requestId !== routeStartRequestId) return;
          if (requestId !== routeStartRequestId) return;
          suggestions.innerHTML = '';
          if (routePlannerHint) routePlannerHint.textContent = 'Nie udało się wyszukać adresu (serwer geokodowania nie odpowiada).';
        }
      }, 250);
    });

    input.addEventListener('keydown', async (e) => {
      const results = input._searchResults || [];
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || (e.key === 'Tab' && results.length > 0)) {
        if (!results.length) return;
        e.preventDefault();
        const dir = (e.key === 'ArrowUp' || (e.key === 'Tab' && e.shiftKey)) ? -1 : 1;
        input._highlightedIndex = (input._highlightedIndex + dir + results.length) % results.length;
        updateInlineSuggestionsHighlight(suggestions, input._highlightedIndex);
        suggestions.children[input._highlightedIndex]?.scrollIntoView({ block: 'nearest' });
      } else if (e.key === 'Enter') {
        e.preventDefault();
        const query = input.value.trim();
        if (!query) return;
        if (results.length > 0) {
          selectInlinePlace(point, results[input._highlightedIndex >= 0 ? input._highlightedIndex : 0], input, suggestions);
          return;
        }
        clearTimeout(inlineSearchDebounceTimer);
        if (routePlannerHint) routePlannerHint.textContent = 'Wyszukiwanie...';
        try {
          const ctrl = new AbortController();
          const timer = setTimeout(() => ctrl.abort(), 4000);
          const raw = await fetchInlineGeocodeFeatures(query, ctrl.signal);
          clearTimeout(timer);
          const parsed = raw.map(parseInlinePhotonFeature).filter(Boolean);
          if (parsed.length > 0) selectInlinePlace(point, parsed[0], input, suggestions);
          else if (routePlannerHint) routePlannerHint.textContent = 'Nie znaleziono adresu.';
        } catch {
          if (routePlannerHint) routePlannerHint.textContent = 'Nie udało się wyszukać adresu.';
        }
      } else if (e.key === 'Escape' && suggestions.children.length > 0) {
        e.stopPropagation();
        suggestions.innerHTML = '';
        input._searchResults = [];
        input._highlightedIndex = -1;
      }
    });
  }

  function reorderInlinePoints(fromIndex, toIndex) {
    if (fromIndex === toIndex || fromIndex < 0 || toIndex < 0 || fromIndex >= inlineRouteState.points.length || toIndex >= inlineRouteState.points.length) return;
    routePlannerStops?.querySelectorAll('.route-point-row input.route-field').forEach((inp, idx) => {
      if (inlineRouteState.points[idx] && !inlineRouteState.points[idx].place && inp.value) {
        inlineRouteState.points[idx]._pendingQuery = inp.value;
      }
    });
    const [point] = inlineRouteState.points.splice(fromIndex, 1);
    inlineRouteState.points.splice(toIndex, 0, point);
    normalizePointTypes();
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();
  }

  function renderInlineRouteLists() {
    if (!routePlannerStops) return;
    routePlannerStops.innerHTML = '';

    if (!inlineRouteState.points.length) {
      const emptyBox = document.createElement('div');
      emptyBox.className = 'route-empty-stops';
      const emptyPlus = document.createElement('button');
      emptyPlus.type = 'button';
      emptyPlus.className = 'menu-action-btn';
      emptyPlus.textContent = '+ Dodaj punkt startowy';
      emptyPlus.addEventListener('click', () => {
        inlinePointColorSequence = 0;
        const p = { type: 'start', place: null };
        assignPointColor(p);
        inlineRouteState.points.push(p);
        renderInlineRouteMarkers();
        routePlannerStops.querySelector('input')?.focus();
      });
      emptyBox.appendChild(emptyPlus);
      routePlannerStops.appendChild(emptyBox);
    }

    inlineRouteState.points.forEach((point, index) => {
      const item = document.createElement('li');
      item.className = `route-point-row route-${point.type}-row`;
      item.dataset.pointIndex = String(index);
      const color = assignPointColor(point);
      item.style.borderLeft = `4px solid ${color}`;
      item.style.background = `linear-gradient(90deg, ${color}26 0%, rgba(30, 41, 59, 0.6) 42px, #1e293b 100%)`;

      const suggestions = document.createElement('div');
      suggestions.className = 'route-point-suggestions';

      const input = document.createElement('input');
      input.type = 'search';
      input.setAttribute('role', 'searchbox');
      input.className = 'route-field';
      input.autocomplete = 'off';
      input.name = `route_stop_${index}`;
      input.value = point.place ? inlineRoutePlaceLabel(point.place) : (point._pendingQuery || '');
      input.placeholder = point.place ? 'Wpisz adres' : (index === 0 ? 'Wpisz miejsce startu' : 'Wpisz punkt trasy');
      setupRouteInputEvents(input, point, suggestions);
      item.appendChild(input);
      item.appendChild(suggestions);

      const dragHandle = document.createElement('button');
      dragHandle.type = 'button';
      dragHandle.className = 'route-drag-handle';
      dragHandle.setAttribute('aria-label', 'Przeciągnij, aby zmienić kolejność punktu');
      dragHandle.title = 'Przeciągnij, aby zmienić kolejność (lub użyj strzałek góra/dół)';
      dragHandle.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="8" cy="5" r="2"/><circle cx="16" cy="5" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="8" cy="19" r="2"/><circle cx="16" cy="19" r="2"/></svg>';
      item.appendChild(dragHandle);

      const remove = document.createElement('button');
      remove.type = 'button';
      remove.className = 'route-point-remove';
      remove.setAttribute('aria-label', 'Usuń punkt trasy');
      remove.innerHTML = '&times;';
      remove.addEventListener('click', () => {
        inlineRouteState.points.splice(index, 1);
        normalizePointTypes();
        if (inlineRouteState.points.length === 0) inlinePointColorSequence = 0;
        renderInlineRouteMarkers();
        scheduleInlineRouteCalculation();
      });
      item.appendChild(remove);
      routePlannerStops.appendChild(item);

      bindVerticalItemDrag({
        container: routePlannerStops,
        item,
        handle: dragHandle,
        itemSelector: '.route-point-row',
        handleSelector: '.route-drag-handle',
        scrollContainerSelector: '.route-planner-scroll-body',
        allowRowDrag: true,
        rowIgnoreSelector: 'input, button, .route-point-suggestions, .route-start-suggestion',
        prepareGhost: (orig, ghost) => {
          ghost.querySelector('.route-point-suggestions')?.remove();
          const oi = orig.querySelector('input');
          const gi = ghost.querySelector('input');
          if (oi && gi) gi.value = oi.value;
        },
        onReorder: reorderInlinePoints
      });

      const plus = document.createElement('button');
      plus.type = 'button';
      plus.className = 'route-insert-btn';
      plus.textContent = '+';
      plus.title = 'Dodaj punkt trasy';
      plus.addEventListener('click', () => {
        const newPoint = { type: 'stop', place: null };
        assignPointColor(newPoint, inlineRouteState.points[index], inlineRouteState.points[index + 1]);
        inlineRouteState.points.splice(index + 1, 0, newPoint);
        normalizePointTypes();
        renderInlineRouteMarkers();
        scheduleInlineRouteCalculation();
        routePlannerStops.querySelector(`[data-point-index="${index + 1}"] input`)?.focus();
      });
      routePlannerStops.appendChild(plus);
    });

    updateGoogleMapsOutputIfVisible();
  }

  function renderInlineRouteMarkers() {
    renderMapMarkersOnly();
    renderInlineRouteLists();
  }

  function getUserAvoidanceSettingsKey() {
    const user = getCurrentUser();
    const profileId = getActiveProfileId();
    const userId = user?.user_id || user?.username || '';
    if (userId || profileId) return `nnaper_route_avoidance_settings_${userId || 'anon'}${profileId ? `_${profileId}` : ''}`;
    return 'nnaper_route_avoidance_settings';
  }

  function loadCustomAvoidanceSettings() {
    return readJSON(getUserAvoidanceSettingsKey(), null) || readJSON('nnaper_route_avoidance_settings', null);
  }

  function saveUserAvoidanceSettings() {
    const list = document.querySelector('.route-clean-sliders-list');
    if (!list) return;
    const rows = Array.from(list.querySelectorAll('.route-compact-slider-row'));
    const order = rows.map((r) => r.dataset.avoidId).filter(Boolean);
    const checked = {};
    rows.forEach((r) => {
      const chk = r.querySelector('.route-avoid-checkbox');
      if (r.dataset.avoidId && chk) checked[r.dataset.avoidId] = chk.checked;
    });
    const inpMin = list.querySelector('#inp-av-min-speed');
    const inpMax = list.querySelector('#inp-av-max-speed');
    const settings = {
      order,
      checked,
      avoid_below_speed_kmh: inpMin ? parseInt(inpMin.value, 10) || 50 : 50,
      avoid_above_speed_kmh: inpMax ? parseInt(inpMax.value, 10) || 90 : 90
    };
    writeJSON(getUserAvoidanceSettingsKey(), settings);
    writeJSON('nnaper_route_avoidance_settings', settings);
  }

  function updateAvoidancePreferencesFromUI(shouldRecalculate = true) {
    const list = document.querySelector('.route-clean-sliders-list');
    if (!list) return;
    const rows = Array.from(list.querySelectorAll('.route-compact-slider-row'));
    let rankWeight = 9;
    rows.forEach((row) => {
      const avoidId = row.dataset.avoidId;
      const isChecked = Boolean(row.querySelector('.route-avoid-checkbox')?.checked);
      const cfg = AVERSION_SLIDERS_CONFIG.find((c) => c.rngId === avoidId);
      if (!cfg) return;
      row.classList.toggle('is-active', isChecked);
      if (isChecked) {
        routePreferences[cfg.prefKey] = rankWeight;
        if (cfg.boolKey) routePreferences[cfg.boolKey] = true;
        rankWeight = Math.max(1, rankWeight - 1);
      } else {
        routePreferences[cfg.prefKey] = 0;
        if (cfg.boolKey) routePreferences[cfg.boolKey] = false;
      }
    });
    saveUserAvoidanceSettings();
    if (shouldRecalculate) scheduleInlineRouteCalculation();
  }

  function syncAvoidanceFromStorage() {
    const list = document.querySelector('.route-clean-sliders-list');
    if (!list) return;
    const settings = loadCustomAvoidanceSettings();
    if (settings && Array.isArray(settings.order)) {
      const rowMap = new Map(Array.from(list.querySelectorAll('.route-compact-slider-row')).map((r) => [r.dataset.avoidId, r]));
      settings.order.forEach((id) => {
        const r = rowMap.get(id);
        if (r) { list.appendChild(r); rowMap.delete(id); }
      });
      rowMap.forEach((r) => list.appendChild(r));
    }
    if (settings?.checked) {
      list.querySelectorAll('.route-compact-slider-row').forEach((r) => {
        const id = r.dataset.avoidId;
        const chk = r.querySelector('.route-avoid-checkbox');
        if (chk && id && settings.checked[id] !== undefined) {
          chk.checked = Boolean(settings.checked[id]);
          r.classList.toggle('is-active', chk.checked);
        }
      });
    }
    if (settings?.avoid_below_speed_kmh) {
      const inpMin = list.querySelector('#inp-av-min-speed');
      if (inpMin) inpMin.value = String(settings.avoid_below_speed_kmh);
      routePreferences.avoid_below_speed_kmh = settings.avoid_below_speed_kmh;
    }
    if (settings?.avoid_above_speed_kmh) {
      const inpMax = list.querySelector('#inp-av-max-speed');
      if (inpMax) inpMax.value = String(settings.avoid_above_speed_kmh);
      routePreferences.avoid_above_speed_kmh = settings.avoid_above_speed_kmh;
    }
    updateAvoidancePreferencesFromUI(false);
  }

  function renderAvoidPointsUI() {
    const sec = document.getElementById('route-avoid-section');
    const listEl = document.getElementById('route-avoid-list');
    if (!sec || !listEl) return;
    if (!routeAvoidPoints.length) {
      sec.style.display = 'none';
      listEl.innerHTML = '';
      return;
    }
    sec.style.display = 'block';
    listEl.innerHTML = '';
    routeAvoidPoints.forEach((ap, idx) => {
      const row = document.createElement('div');
      row.className = 'route-avoid-item-row';
      row.innerHTML = `
        <button type="button" class="btn-route-avoid-jump" title="Pokaż punkt na mapie">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="22" y1="12" x2="18" y2="12"/><line x1="6" y1="12" x2="2" y2="12"/><line x1="12" y1="6" x2="12" y2="2"/><line x1="12" y1="22" x2="12" y2="18"/></svg>
          <span>Punkt #${idx + 1}</span>
        </button>
        <div class="route-avoid-item-controls">
          <input type="number" class="route-avoid-radius-input" min="50" max="5000" step="50" value="${ap.radius_m || 300}" title="Promień unikania (m)" />
          <span class="route-avoid-unit">m</span>
          <button type="button" class="btn-route-avoid-del" title="Usuń punkt unikania" aria-label="Usuń punkt unikania">&times;</button>
        </div>
      `;
      row.querySelector('.btn-route-avoid-jump')?.addEventListener('click', () => {
        map.flyTo({ center: [ap.lon, ap.lat], zoom: Math.max(map.getZoom(), 15), duration: 700 });
      });
      row.querySelector('.route-avoid-radius-input')?.addEventListener('change', (e) => {
        ap.radius_m = Math.max(50, parseFloat(e.target.value) || 300);
        renderAvoidZonesOnMap();
        scheduleInlineRouteCalculation();
      });
      row.querySelector('.btn-route-avoid-del')?.addEventListener('click', () => {
        routeAvoidPoints.splice(idx, 1);
        renderAvoidZonesOnMap();
        renderAvoidPointsUI();
        scheduleInlineRouteCalculation();
      });
      listEl.appendChild(row);
    });
  }

  function setupAdvancedRouteControlsUI() {
    if (!routePlannerPanel || document.getElementById('route-advanced-controls-box')) return;
    const box = document.createElement('div');
    box.id = 'route-advanced-controls-box';
    box.className = 'route-controls-clean-panel';

    const dragIcon = '<svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="8" cy="5" r="2"/><circle cx="16" cy="5" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="8" cy="19" r="2"/><circle cx="16" cy="19" r="2"/></svg>';
    const sliderRow = (id, chkId, labelHtml) => `
      <div class="route-compact-slider-row" data-avoid-id="${id}">
        <button type="button" class="route-drag-handle route-avoid-drag-handle" title="Przeciągnij, aby zmienić priorytet" aria-label="Zmień priorytet">${dragIcon}</button>
        <input type="checkbox" id="${chkId}" class="route-avoid-checkbox" />
        ${labelHtml}
      </div>
    `;

    box.innerHTML = `
      <div class="route-quick-actions-row">
        <button type="button" id="btn-route-use-my-loc" class="route-clean-btn route-clean-btn-blue">Moja lokalizacja</button>
        <button type="button" id="btn-route-pick-avoid" class="route-clean-btn route-clean-btn-red">+ Punkt unikania</button>
      </div>
      <div id="route-avoid-section" class="route-clean-section" style="display:none;">
        <div class="route-avoid-header"><span class="route-clean-section-title route-avoid-title">Punkty unikania</span></div>
        <div id="route-avoid-list" class="route-avoid-list"></div>
      </div>
      <details id="route-prefs-details" class="route-advanced-box route-clean-details" open>
        <summary class="route-clean-summary">Wagi unikania przeszkód i dróg (0–9)</summary>
        <div class="route-clean-sliders-list">
          ${sliderRow('rng-av-traversed', 'chk-av-traversed', '<label for="chk-av-traversed" class="route-compact-slider-label">Przebyte już drogi</label>')}
          ${sliderRow('rng-av-highways', 'chk-av-highways', '<label for="chk-av-highways" class="route-compact-slider-label">Autostrady i ekspresówki</label>')}
          ${sliderRow('rng-av-slow', 'chk-av-slow', '<div class="route-compact-slider-label route-slider-label-speed"><span>Drogi &lt;</span><input type="number" id="inp-av-min-speed" class="route-inline-speed-input" min="10" max="140" step="5" value="50" /><span>km/h</span></div>')}
          ${sliderRow('rng-av-fast', 'chk-av-fast', '<div class="route-compact-slider-label route-slider-label-speed"><span>Drogi &gt;</span><input type="number" id="inp-av-max-speed" class="route-inline-speed-input" min="10" max="140" step="5" value="90" /><span>km/h</span></div>')}
          ${sliderRow('rng-av-bumps', 'chk-av-bumps', '<label for="chk-av-bumps" class="route-compact-slider-label">Progi zwalniające</label>')}
          ${sliderRow('rng-av-signals', 'chk-av-signals', '<label for="chk-av-signals" class="route-compact-slider-label">Sygnalizacja świetlna</label>')}
          ${sliderRow('rng-av-inter', 'chk-av-inter', '<label for="chk-av-inter" class="route-compact-slider-label">Skrzyżowania</label>')}
          ${sliderRow('rng-av-cross', 'chk-av-cross', '<label for="chk-av-cross" class="route-compact-slider-label">Przejścia dla pieszych</label>')}
          ${sliderRow('rng-av-round', 'chk-av-round', '<label for="chk-av-round" class="route-compact-slider-label">Ronda</label>')}
        </div>
      </details>
      <div class="route-clean-section" id="route-recreation-generator-section">
        <div class="route-recreation-head">
          <span class="route-recreation-title">Generator trasy rekreacyjnej</span>
          <input type="checkbox" id="chk-route-auto-mode" checked hidden />
        </div>
        <div id="route-auto-params" class="route-auto-params">
          <div class="route-auto-grid">
            <label class="route-clean-metric-field">
              <span>Długość km</span>
              <input type="number" id="inp-route-target-km" min="1" max="500" step="1" value="25" class="route-clean-num-input" />
            </label>
            <label class="route-clean-metric-field">
              <span>Czas min</span>
              <input type="number" id="inp-route-target-min" min="1" max="600" step="1" value="35" class="route-clean-num-input" />
            </label>
          </div>
          <label class="route-clean-subtoggle">
            <input type="checkbox" id="chk-route-auto-loop" checked />
            <span>Pętla powrotna do startu</span>
          </label>
          <button type="button" id="btn-route-generate-auto" class="route-clean-primary-btn">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><polygon points="5 3 19 12 5 21 5 3"></polygon></svg>
            <span>Generuj</span>
          </button>
        </div>
      </div>
    `;

    const listSec = routePlannerPanel.querySelector('.route-list-section');
    if (listSec?.parentNode) listSec.parentNode.insertBefore(box, listSec.nextSibling);
    else routePlannerPanel.insertBefore(box, routePlannerStats);

    box.querySelector('#btn-route-use-my-loc')?.addEventListener('click', () => {
      locateUserOnMap?.((coords) => {
        if (!coords) return;
        const lon = coords.lon ?? coords.longitude;
        const lat = coords.lat ?? coords.latitude;
        if (typeof lon === 'number' && typeof lat === 'number') setStartPointFromCoords(lon, lat, 'Moja lokalizacja');
      });
    });

    const btnPickAvoid = box.querySelector('#btn-route-pick-avoid');
    btnPickAvoid?.addEventListener('click', () => {
      pickingAvoidPointOnMap = !pickingAvoidPointOnMap;
      btnPickAvoid.classList.toggle('active', pickingAvoidPointOnMap);
      btnPickAvoid.textContent = pickingAvoidPointOnMap ? 'Kliknij na mapie...' : '+ Punkt unikania';
      if (routePlannerHint) {
        routePlannerHint.textContent = pickingAvoidPointOnMap
          ? 'Kliknij lewym przyciskiem na mapie, aby postawić punkt unikania.'
          : 'Punkt unikania można też dodać prawym przyciskiem myszy.';
      }
    });

    map.on('click', (e) => {
      if (!pickingAvoidPointOnMap) return;
      pickingAvoidPointOnMap = false;
      btnPickAvoid?.classList.remove('active');
      if (btnPickAvoid) btnPickAvoid.textContent = '+ Punkt unikania';
      addAvoidPoint(e.lngLat.lng, e.lngLat.lat, 300);
    });

    const inpKm = box.querySelector('#inp-route-target-km');
    const inpMin = box.querySelector('#inp-route-target-min');
    const chkLoop = box.querySelector('#chk-route-auto-loop');
    const btnGenAuto = box.querySelector('#btn-route-generate-auto');

    inpKm?.addEventListener('input', () => { autoRouteConfig.target_km = parseFloat(inpKm.value) || 0; });
    inpMin?.addEventListener('input', () => { autoRouteConfig.target_minutes = parseFloat(inpMin.value) || 0; });
    chkLoop?.addEventListener('change', () => { autoRouteConfig.return_to_start = chkLoop.checked; });

    btnGenAuto?.addEventListener('click', async () => {
      const km = parseFloat(inpKm?.value || '0') || 0;
      const min = parseFloat(inpMin?.value || '0') || 0;
      if (km <= 0 && min <= 0) {
        if (routePlannerStats) routePlannerStats.textContent = 'Podaj długość (km) lub czas (min) trasy rekreacyjnej.';
        return;
      }
      autoRouteConfig.enabled = true;
      autoRouteConfig.target_km = km;
      autoRouteConfig.target_minutes = min;
      autoRouteConfig.return_to_start = Boolean(chkLoop?.checked);

      const originalHtml = btnGenAuto.innerHTML;
      btnGenAuto.disabled = true;
      btnGenAuto.textContent = 'Generowanie...';
      try {
        const validPts = inlineRouteState.points.filter((p) => p?.place);
        if (validPts.length === 0) {
          const c = map.getCenter();
          setStartPointFromCoords(c.lng, c.lat, `${c.lat.toFixed(4)}, ${c.lng.toFixed(4)}`);
        } else if (autoRouteConfig.return_to_start) {
          inlineRouteState.points = [validPts[0]];
        } else if (validPts.length >= 2 && validPts.length !== 10) {
          inlineRouteState.points = [validPts[0], validPts[validPts.length - 1]];
        } else {
          inlineRouteState.points = [validPts[0]];
        }
        await calculateInlineRoute(true);
      } finally {
        btnGenAuto.disabled = false;
        btnGenAuto.innerHTML = originalHtml;
      }
    });

    const bindSpeedInput = (inputEl, prefKey, aversionKey, avoidKey, defVal) => {
      if (!inputEl) return;
      inputEl.value = String(routePreferences[prefKey] || defVal);
      inputEl.addEventListener('click', (e) => e.stopPropagation());
      inputEl.addEventListener('keydown', (e) => e.stopPropagation());
      const commit = () => {
        let val = parseInt(inputEl.value, 10);
        if (Number.isNaN(val) || val < 10) val = 10;
        if (val > 140) val = 140;
        inputEl.value = String(val);
        routePreferences[prefKey] = val;
        saveUserAvoidanceSettings();
        if (routePreferences[aversionKey] > 0 || routePreferences[avoidKey]) scheduleInlineRouteCalculation();
      };
      inputEl.addEventListener('change', commit);
      inputEl.addEventListener('blur', commit);
      inputEl.addEventListener('wheel', (e) => {
        e.preventDefault();
        e.stopPropagation();
        let val = parseInt(inputEl.value, 10) || defVal;
        val = Math.max(10, Math.min(140, val + (e.deltaY < 0 ? 5 : -5)));
        inputEl.value = String(val);
        routePreferences[prefKey] = val;
        saveUserAvoidanceSettings();
        if (routePreferences[aversionKey] > 0 || routePreferences[avoidKey]) scheduleInlineRouteCalculation();
      }, { passive: false });
    };

    bindSpeedInput(box.querySelector('#inp-av-min-speed'), 'avoid_below_speed_kmh', 'aversion_below_speed', 'avoid_below_speed', 50);
    bindSpeedInput(box.querySelector('#inp-av-max-speed'), 'avoid_above_speed_kmh', 'aversion_above_speed', 'avoid_above_speed', 90);

    const listContainer = box.querySelector('.route-clean-sliders-list');
    if (listContainer) {
      listContainer.querySelectorAll('.route-compact-slider-row').forEach((row) => {
        const handle = row.querySelector('.route-avoid-drag-handle');
        const chk = row.querySelector('.route-avoid-checkbox');
        chk?.addEventListener('change', () => updateAvoidancePreferencesFromUI(true));
        if (handle) {
          bindVerticalItemDrag({
            container: listContainer,
            item: row,
            handle,
            itemSelector: '.route-compact-slider-row',
            handleSelector: '.route-avoid-drag-handle',
            scrollContainerSelector: '.route-planner-scroll-body',
            ghostClass: 'route-point-ghost route-compact-slider-row-ghost',
            indicatorClass: 'route-drop-indicator route-avoid-drop-indicator',
            prepareGhost: (orig, ghost) => {
              const oc = orig.querySelector('input[type="checkbox"]');
              const gc = ghost.querySelector('input[type="checkbox"]');
              if (oc && gc) gc.checked = oc.checked;
              const on = orig.querySelector('input[type="number"]');
              const gn = ghost.querySelector('input[type="number"]');
              if (on && gn) gn.value = on.value;
            },
            onReorder: (fromIdx, toIdx) => {
              const rows = Array.from(listContainer.querySelectorAll('.route-compact-slider-row'));
              const moving = rows[fromIdx];
              if (!moving) return;
              if (toIdx >= rows.length - 1) listContainer.appendChild(moving);
              else if (toIdx > fromIdx) listContainer.insertBefore(moving, rows[toIdx + 1]);
              else listContainer.insertBefore(moving, rows[toIdx]);
              updateAvoidancePreferencesFromUI(true);
            }
          });
        }
      });
      syncAvoidanceFromStorage();
    }
  }

  function setStartPointFromCoords(lon, lat, label) {
    const place = { lon: Number(lon), lat: Number(lat), name: label, display_name: label };
    let targetPoint;
    if (!inlineRouteState.points.length) {
      targetPoint = { type: 'start', place };
      assignPointColor(targetPoint);
      inlineRouteState.points.push(targetPoint);
    } else {
      inlineRouteState.points[0].place = place;
      targetPoint = inlineRouteState.points[0];
    }
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();
    reverseGeocodeInlinePoint(targetPoint);
  }

  function renderCalculatedLegs(legs, shouldAutoGenerate, routePoints) {
    clearInlineRouteLayer();
    const segmentRoutes = [];
    legs.forEach((leg, index) => {
      const geom = leg.geometry || { type: 'LineString', coordinates: leg.coordinates };
      segmentRoutes.push({
        distance: leg.distance_m ?? leg.distance ?? 0,
        duration: leg.duration_s ?? leg.duration ?? 0,
        geometry: geom
      });
      const sourceId = `inline-planned-route-source-${index}`;
      const casingId = `inline-planned-route-casing-${index}`;
      const layerId = `inline-planned-route-${index}`;
      map.addSource(sourceId, { type: 'geojson', data: { type: 'Feature', geometry: geom, properties: {} } });
      map.addLayer({
        id: casingId,
        type: 'line',
        source: sourceId,
        layout: { 'line-cap': 'round', 'line-join': 'round', 'line-sort-key': 100000 },
        paint: { 'line-color': '#020617', 'line-width': 9, 'line-opacity': 0.85 }
      });
      map.addLayer({
        id: layerId,
        type: 'line',
        source: sourceId,
        layout: { 'line-cap': 'round', 'line-join': 'round', 'line-sort-key': 100001 },
        paint: {
          'line-color': shouldAutoGenerate ? '#0284c7' : (routePoints?.[index] ? assignPointColor(routePoints[index]) : ROUTE_SEGMENT_COLORS[index % ROUTE_SEGMENT_COLORS.length]),
          'line-width': 5.5,
          'line-opacity': 1
        }
      });
    });
    activeSegmentCount = legs.length;
    bringInlineRouteLayersToFront();
    return segmentRoutes;
  }

  async function requestOsrmRoutes(coordinates, calculationId) {
    const resp = await fetch(`${getOsrmUrl()}/route/v1/driving/${coordinates}?overview=full&steps=false&geometries=geojson&alternatives=false`);
    if (calculationId !== inlineRouteCalculationId) return [];
    if (!resp.ok) throw new Error(`OSRM zwrócił ${resp.status}`);
    const data = await resp.json();
    return Array.isArray(data.routes)
      ? data.routes.filter((r) => Array.isArray(r.geometry?.coordinates) && r.geometry.coordinates.length >= 2)
      : [];
  }

  function scheduleInlineRouteCalculation() {
    clearTimeout(inlineRouteCalculationTimer);
    inlineRouteCalculationId++;
    lastCalculatedPlannedRoute = null;
    syncNavButtonsState();
    clearInlineRouteLayer();
    const validCount = inlineRouteState.points.filter((p) => p?.place).length;
    if (routePlannerStats) {
      if (validCount === 0) routePlannerStats.textContent = '';
      else if (validCount < 2 && !autoRouteConfig.enabled) routePlannerStats.textContent = 'Wybierz co najmniej dwa punkty trasy (lub użyj generatora trasy).';
      else routePlannerStats.textContent = 'Wyznaczanie trasy...';
    }
    inlineRouteCalculationTimer = setTimeout(() => calculateInlineRoute(false), 350);
  }

  async function calculateInlineRoute(forceAutoGenerate = false) {
    const calculationId = ++inlineRouteCalculationId;
    const routePoints = inlineRouteState.points.filter((p) => p?.place);
    const points = routePoints.map((p) => p.place);
    const shouldAutoGenerate = forceAutoGenerate || (autoRouteConfig.enabled && points.length === 1);

    if (points.length < 2 && !(shouldAutoGenerate && points.length >= 1)) {
      clearInlineRouteLayer();
      if (routePlannerStats) {
        routePlannerStats.textContent = points.length === 1 ? 'Wybierz co najmniej dwa punkty trasy lub użyj generatora trasy.' : '';
      }
      return;
    }

    if (points.some((p) => !Number.isFinite(Number(p.lon)) || !Number.isFinite(Number(p.lat)))) {
      if (routePlannerStats) routePlannerStats.textContent = 'Jeden z punktów ma nieprawidłowe współrzędne.';
      return;
    }

    if (routePlannerStats) routePlannerStats.textContent = 'Wyznaczanie trasy...';
    clearInlineRouteLayer();

    try {
      const planData = await apiJson('/api/route/plan', {
        method: 'POST',
        json: {
          points: points.map((p) => [Number(p.lon), Number(p.lat)]),
          avoid_points: routeAvoidPoints,
          avoid_mode: 'exclude',
          preferences: routePreferences,
          auto_generate: shouldAutoGenerate,
          target_km: autoRouteConfig.target_km,
          target_minutes: autoRouteConfig.target_minutes,
          return_to_start: autoRouteConfig.return_to_start,
          profile_id: getActiveProfileId()
        },
        skipAuthEvent: true
      });
      if (calculationId !== inlineRouteCalculationId) return;
      if (Array.isArray(planData.coordinates) && planData.coordinates.length >= 2) {
        if (shouldAutoGenerate) {
          if (inlineRouteState.points.length > 1) inlineRouteState.points = [inlineRouteState.points[0]];
          clearInlineRouteMarkers();
        }
        const legs = (shouldAutoGenerate || !Array.isArray(planData.legs) || !planData.legs.length)
          ? [{ distance_m: planData.distance_m, duration_s: planData.duration_s, coordinates: planData.coordinates }]
          : planData.legs;
        const segmentRoutes = renderCalculatedLegs(legs, shouldAutoGenerate, routePoints);
        if (shouldAutoGenerate) {
          try {
            const bounds = new maplibregl.LngLatBounds(planData.coordinates[0], planData.coordinates[0]);
            planData.coordinates.forEach((c) => bounds.extend(c));
            map.fitBounds(bounds, { padding: 70, maxZoom: 15, duration: 750 });
          } catch {}
        }
        const obs = planData.obstacles || {};
        const statsParts = [
          `Przejścia: ${obs.crossings || 0}`,
          `Progi: ${obs.speed_bumps || 0}`,
          `Światła: ${obs.traffic_signals || 0}`,
          `Ronda: ${obs.roundabouts || 0}`,
          `Nowe drogi: ${obs.new_roads_percent !== undefined ? obs.new_roads_percent : 100}%`
        ];
        if (planData.source === 'global_osrm') {
          statsParts.push('(Global OSRM)');
        }
        const extraStats = statsParts.join(' | ');
        renderRouteStatsWithFuel(planData.distance_m, planData.duration_s, extraStats, planData.coordinates, calculationId);
        lastCalculatedPlannedRoute = {
          points: inlineRouteState.points.filter((p) => p?.place).map((p) => ({ ...p.place, name: inlineRoutePlaceLabel(p.place) })),
          segmentRoutes,
          coordinates: planData.coordinates,
          steps: Array.isArray(planData.steps) ? planData.steps : [],
          cameras: [],
          distance: planData.distance_m,
          duration: planData.duration_s,
          isAuto: Boolean(shouldAutoGenerate)
        };
        syncNavButtonsState();
        updateGoogleMapsOutputIfVisible();
        return;
      }
    } catch (err) {
      console.warn('Fallback z /api/route/plan do OSRM:', err);
    }

    // Fallback to direct OSRM
    try {
      const osrmLegs = [];
      for (let i = 0; i < points.length - 1; i++) {
        const coords = `${points[i].lon},${points[i].lat};${points[i + 1].lon},${points[i + 1].lat}`;
        const routes = await requestOsrmRoutes(coords, calculationId);
        if (calculationId !== inlineRouteCalculationId) return;
        if (!routes.length) throw new Error(`Brak trasy dla odcinka ${i + 1}`);
        osrmLegs.push(routes[0]);
      }
      const segmentRoutes = renderCalculatedLegs(osrmLegs, false, routePoints);
      const distance = segmentRoutes.reduce((sum, s) => sum + Number(s.distance || 0), 0);
      const duration = segmentRoutes.reduce((sum, s) => sum + Number(s.duration || 0), 0);
      const allCoords = segmentRoutes.flatMap((s) => (Array.isArray(s.geometry?.coordinates) ? s.geometry.coordinates : []));
      renderRouteStatsWithFuel(distance, duration, '', allCoords, calculationId);
      lastCalculatedPlannedRoute = {
        points: routePoints.map((p) => ({ ...p.place, name: inlineRoutePlaceLabel(p.place) })),
        segmentRoutes,
        coordinates: allCoords,
        steps: [],
        cameras: [],
        distance,
        duration,
        isAuto: false
      };
      syncNavButtonsState();
      updateGoogleMapsOutputIfVisible();
    } catch (err) {
      lastCalculatedPlannedRoute = null;
      syncNavButtonsState();
      clearInlineRouteLayer();
      if (routePlannerStats) routePlannerStats.textContent = 'Nie udało się wyznaczyć trasy.';
      console.error('Błąd wyznaczania trasy OSRM:', err);
    }
  }

  function renderRouteStatsWithFuel(distanceMeters, durationSeconds, extraStats = '', routeCoords = [], calculationId = 0) {
    if (!routePlannerStats) return;
    const distKm = Math.max(0, Number(distanceMeters) || 0) / 1000;
    const durMin = Math.round((Number(durationSeconds) || 0) / 60);
    const savedFuel = readJSON('nnaper_fuel_calc', null) || { burn: 7.0, price: 6.4 };
    const burn = Number.isFinite(Number(savedFuel.burn)) ? Number(savedFuel.burn) : 7.0;
    const price = Number.isFinite(Number(savedFuel.price)) ? Number(savedFuel.price) : 6.4;

    const est = computeTripFuelEstimate(distKm, burn, price);
    routePlannerStats.innerHTML = `
      <div><strong>Dystans: ${distKm.toFixed(1)} km | Czas: ${durMin} min</strong></div>
      ${extraStats ? `<div class="route-stats-extra">${escapeHtml(extraStats)}</div>` : ''}
      <div class="route-fuel-calc">
        <div class="route-fuel-inputs">
          <label>Spalanie <input type="number" id="route-fuel-burn" min="0" max="40" step="0.1" value="${burn}" /> L/100</label>
          <label>Cena <input type="number" id="route-fuel-price" min="0" max="25" step="0.05" value="${price}" /> zł/L</label>
        </div>
        <div class="route-fuel-result" id="route-fuel-result">Szac. paliwo: <strong>${est.liters.toFixed(1)} L</strong> (~<strong>${est.cost.toFixed(0)} zł</strong>)</div>
      </div>
      <div id="route-briefing-box" class="route-briefing-box" style="display: none;"></div>
    `;

    const burnInput = routePlannerStats.querySelector('#route-fuel-burn');
    const priceInput = routePlannerStats.querySelector('#route-fuel-price');
    const resEl = routePlannerStats.querySelector('#route-fuel-result');
    const recalc = () => {
      const b = parseFloat(burnInput?.value) || 0;
      const p = parseFloat(priceInput?.value) || 0;
      writeJSON('nnaper_fuel_calc', { burn: b, price: p });
      const next = computeTripFuelEstimate(distKm, b, p);
      if (resEl) {
        resEl.innerHTML = `Szac. paliwo: <strong>${next.liters.toFixed(1)} L</strong> (~<strong>${next.cost.toFixed(0)} zł</strong>)`;
      }
    };
    burnInput?.addEventListener('input', recalc);
    priceInput?.addEventListener('input', recalc);

    if (Array.isArray(routeCoords) && routeCoords.length >= 2) {
      fetchAndRenderRouteBriefing(routeCoords, calculationId);
    }
  }

  async function fetchAndRenderRouteBriefing(routeCoords, calculationId) {
    const box = routePlannerStats?.querySelector('#route-briefing-box');
    if (!box) return;
    box.style.display = 'flex';
    box.innerHTML = '<div class="route-briefing-loading">Analiza fotoradarów, OPP i pogody IMGW na trasie...</div>';

    try {
      const data = await apiJson('/api/route/briefing', {
        method: 'POST',
        json: { coordinates: routeCoords },
        skipAuthEvent: true
      });
      if (calculationId && calculationId !== inlineRouteCalculationId) return;
      const targetBox = routePlannerStats?.querySelector('#route-briefing-box');
      if (!targetBox) return;

      targetBox.replaceChildren();
      const title = document.createElement('div');
      title.className = 'route-briefing-title';
      title.textContent = 'Raport trasy (CANARD + IMGW)';
      targetBox.appendChild(title);

      const badges = document.createElement('div');
      badges.className = 'route-briefing-badges';
      const addBadge = (text, cls) => {
        const span = document.createElement('span');
        span.className = `route-briefing-badge ${cls}`;
        span.textContent = text;
        badges.appendChild(span);
      };
      addBadge(`Fotoradary: ${data.speed_cameras_count || 0}`, data.speed_cameras_count > 0 ? 'warn' : 'ok');
      addBadge(`OPP: ${data.opp_count || 0}`, data.opp_count > 0 ? 'opp' : 'ok');
      addBadge(`RedLight: ${data.red_light_count || 0}`, data.red_light_count > 0 ? 'danger' : 'ok');
      targetBox.appendChild(badges);

      if (Array.isArray(data.warnings) && data.warnings.length > 0) {
        data.warnings.forEach((w) => {
          const warnEl = document.createElement('div');
          warnEl.className = 'route-briefing-warning';
          warnEl.textContent = `⚠ IMGW st. ${w.level}: ${w.event} (${w.station})${w.text ? ` — ${w.text}` : ''}`;
          targetBox.appendChild(warnEl);
        });
      }

      if (Array.isArray(data.weather_points) && data.weather_points.length > 0) {
        const weatherList = document.createElement('div');
        weatherList.className = 'route-briefing-weather';
        data.weather_points.forEach((wp) => {
          const row = document.createElement('div');
          row.className = 'route-briefing-weather-row';
          const tempStr = wp.has_temp ? `${Number(wp.temp_c).toFixed(1)}°C` : '--';
          const rainStr = Number(wp.precip_mm) > 0 ? ` · opad ${wp.precip_mm} mm` : '';
          row.textContent = `${wp.label} (${wp.station}): ${tempStr} · wiatr ${Math.round(wp.wind_kmh || 0)} km/h${rainStr}`;
          weatherList.appendChild(row);
        });
        targetBox.appendChild(weatherList);
      }

      if (lastCalculatedPlannedRoute && (!calculationId || calculationId === inlineRouteCalculationId)) {
        lastCalculatedPlannedRoute.cameras = Array.isArray(data.cameras) ? data.cameras : [];
      }

      if (Array.isArray(data.cameras) && data.cameras.length > 0) {
        const camList = document.createElement('div');
        camList.className = 'route-briefing-cam-list';
        data.cameras.forEach((cam) => {
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = 'route-briefing-cam-item';
          const parts = [`${Number(cam.km_from_start || 0).toFixed(1)} km`, cam.label];
          if (cam.road_ref) parts.push(cam.road_ref);
          if (cam.maxspeed) parts.push(`${cam.maxspeed} km/h`);
          if (cam.locality) parts.push(cam.locality);
          btn.textContent = parts.join(' · ');
          btn.title = `${cam.name || cam.label} (${cam.source}) — kliknij, aby przybliżyć`;
          btn.addEventListener('click', () => {
            if (Number.isFinite(Number(cam.lon)) && Number.isFinite(Number(cam.lat))) {
              map.flyTo({ center: [Number(cam.lon), Number(cam.lat)], zoom: 15, duration: 750 });
            }
          });
          camList.appendChild(btn);
        });
        targetBox.appendChild(camList);
      }
    } catch {
      const targetBox = routePlannerStats?.querySelector('#route-briefing-box');
      if (targetBox) targetBox.style.display = 'none';
    }
  }

  function openPanelCommon() {
    document.getElementById('live-center-panel')?.classList.remove('active');
    document.getElementById('btn-search-open-live')?.classList.remove('active');
    document.getElementById('menu')?.classList.remove('live-center-open');
    document.body.classList.remove('live-center-open');
    document.getElementById('menu')?.classList.add('route-planner-open');
    events.emit(EVENTS.MENU_COLLAPSE_RIGHT);
    routePlannerPanel?.classList.remove('collapsed');
    routePlannerPanel?.classList.add('active');
    routePlannerPanel?.setAttribute('aria-hidden', 'false');
    document.getElementById('btn-search-open-planner')?.classList.add('active');
  }

  function openInlineRoutePlanner(destination) {
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = false;
    inlinePointColorSequence = 0;
    const p1 = { type: 'start', place: null };
    assignPointColor(p1);
    const p2 = { type: 'destination', place: destination };
    assignPointColor(p2, p1);
    inlineRouteState = { points: [p1, p2], mode: null };
    openPanelCommon();
    if (routePlannerStats) routePlannerStats.textContent = '';
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();
  }

  function openInlineRoutePlannerFromStart(start) {
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    inlinePointColorSequence = 0;
    const p1 = { type: 'start', place: start };
    assignPointColor(p1);
    inlineRouteState = { points: [p1], mode: null };
    openPanelCommon();
    if (routePlannerStats) routePlannerStats.textContent = '';
    renderInlineRouteMarkers();
    return p1;
  }

  function openEmptyRoutePlanner() {
    events.emit(EVENTS.PLAYBACK_CLOSE);
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    inlinePointColorSequence = 0;
    if (!inlineRouteState.points.length) {
      const p1 = { type: 'start', place: null };
      assignPointColor(p1);
      const p2 = { type: 'destination', place: null };
      assignPointColor(p2, p1);
      inlineRouteState.points = [p1, p2];
    }
    openPanelCommon();
    if (routePlannerStats) routePlannerStats.textContent = '';
    renderInlineRouteMarkers();
  }

  function closeInlineRoutePlanner() {
    routePlannerPanel?.classList.remove('active', 'collapsed');
    routePlannerPanel?.setAttribute('aria-hidden', 'true');
    document.getElementById('menu')?.classList.remove('route-planner-open');
    if (routeStartSuggestions) routeStartSuggestions.innerHTML = '';
    clearInlineRouteLayer();
    clearInlineRouteMarkers();
    clearAvoidMarkersAndZones();
    routeAvoidPoints = [];
    pickingAvoidPointOnMap = false;
    inlineRouteState.points = [];
    lastCalculatedPlannedRoute = null;
    syncNavButtonsState();
    inlinePointColorSequence = 0;
    renderInlineRouteMarkers();
    renderAvoidPointsUI();
    if (routePlannerStats) routePlannerStats.textContent = '';
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    if (routeGoogleOutput) routeGoogleOutput.style.display = 'none';
    if (routeImportFeedback) routeImportFeedback.textContent = '';
    document.getElementById('btn-search-open-planner')?.classList.remove('active');
  }

  function setImportFeedback(msg, isError = false) {
    if (!routeImportFeedback) return;
    clearTimeout(importFeedbackTimer);
    routeImportFeedback.textContent = msg;
    routeImportFeedback.classList.toggle('error', isError);
    if (!isError && msg) {
      importFeedbackTimer = setTimeout(() => { routeImportFeedback.textContent = ''; }, 4000);
    }
  }

  function loadRouteFromGoogleMapsUrl(rawInput) {
    const coords = parseGoogleMapsRouteUrl(rawInput);
    if (coords.length < 2) {
      setImportFeedback('Nie znaleziono poprawnych współrzędnych w podanym linku (wymagane min. 2 punkty).', true);
      return false;
    }
    inlinePointColorSequence = 0;
    inlineRouteState = {
      points: coords.map((c, idx) => {
        const type = idx === 0 ? 'start' : idx === coords.length - 1 ? 'destination' : 'stop';
        const lat = parseFloat(Number(c.lat).toFixed(7));
        const lon = parseFloat(Number(c.lon).toFixed(7));
        const pt = { type, place: { lon, lat, name: `${lat.toFixed(5)}, ${lon.toFixed(5)}`, display_name: `${lat.toFixed(5)}, ${lon.toFixed(5)}` } };
        assignPointColor(pt);
        return pt;
      }),
      mode: null
    };
    openPanelCommon();
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    if (routeStartSuggestions) routeStartSuggestions.innerHTML = '';
    clearInlineRouteLayer();
    renderInlineRouteMarkers();

    const bounds = new maplibregl.LngLatBounds();
    coords.forEach((c) => bounds.extend([c.lon, c.lat]));
    map.fitBounds(bounds, { padding: 90, maxZoom: 15 });

    inlineRouteState.points.forEach((pt) => reverseGeocodeInlinePoint(pt));
    scheduleInlineRouteCalculation();
    updateGoogleMapsOutputIfVisible();
    setImportFeedback(`Wczytano trasę z ${coords.length} punktów.`, false);
    return true;
  }

  function getPlannedRouteData() {
    if (!lastCalculatedPlannedRoute?.segmentRoutes?.length) return null;
    const dense = [];
    const now = Date.now();
    let idx = 0;
    for (const seg of lastCalculatedPlannedRoute.segmentRoutes) {
      for (const [lon, lat] of seg.geometry?.coordinates || []) {
        dense.push({ lat: Number(lat), lon: Number(lon), timestamp: new Date(now + idx++ * 1000).toISOString() });
      }
    }
    if (dense.length < 2) return null;
    const stops = lastCalculatedPlannedRoute.isAuto
      ? []
      : inlineRouteState.points.filter((p) => p?.place).map((p) => ({
          lat: Number(p.place.lat),
          lon: Number(p.place.lon),
          name: inlineRoutePlaceLabel(p.place)
        }));
    return {
      points: dense,
      stops,
      distanceKm: (lastCalculatedPlannedRoute.distance || 0) / 1000,
      durationMin: Math.round((lastCalculatedPlannedRoute.duration || 0) / 60)
    };
  }

  function getActiveRouteForNavigation() {
    if (!lastCalculatedPlannedRoute?.coordinates?.length || lastCalculatedPlannedRoute.coordinates.length < 2) {
      return null;
    }
    return {
      coordinates: lastCalculatedPlannedRoute.coordinates,
      distanceM: Number(lastCalculatedPlannedRoute.distance) || 0,
      durationS: Number(lastCalculatedPlannedRoute.duration) || 0,
      steps: Array.isArray(lastCalculatedPlannedRoute.steps) ? lastCalculatedPlannedRoute.steps : [],
      points: Array.isArray(lastCalculatedPlannedRoute.points) ? lastCalculatedPlannedRoute.points : [],
      cameras: Array.isArray(lastCalculatedPlannedRoute.cameras) ? lastCalculatedPlannedRoute.cameras : [],
      isAuto: Boolean(lastCalculatedPlannedRoute.isAuto)
    };
  }

  async function recalculateFromCurrentPosition(lon, lat) {
    const numLon = Number(lon);
    const numLat = Number(lat);
    if (!Number.isFinite(numLon) || !Number.isFinite(numLat)) return null;
    const validPts = inlineRouteState.points.filter((p) => p?.place);
    if (validPts.length < 2) return null;

    const currentPlace = {
      lon: numLon,
      lat: numLat,
      name: `${numLat.toFixed(5)}, ${numLon.toFixed(5)}`,
      display_name: 'Aktualna pozycja GPS'
    };
    inlineRouteState.points[0].place = currentPlace;
    normalizePointTypes();
    renderMapMarkersOnly();
    await calculateInlineRoute(false);
    return getActiveRouteForNavigation();
  }

  // Context menu buttons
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
      addAvoidPoint(loc.lon, loc.lat, 300);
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
    const place = { name: 'Pobieranie adresu...', display_name: `${loc.lat.toFixed(5)}, ${loc.lon.toFixed(5)}`, lon: loc.lon, lat: loc.lat };
    const emptyPoint = inlineRouteState.points.find((p) => !p.place);
    let targetPoint;
    if (emptyPoint) {
      emptyPoint.place = place;
      targetPoint = emptyPoint;
    } else {
      targetPoint = { type: 'destination', place };
      assignPointColor(targetPoint, inlineRouteState.points[inlineRouteState.points.length - 1]);
      inlineRouteState.points.push(targetPoint);
    }
    normalizePointTypes();
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();
    reverseGeocodeInlinePoint(targetPoint);
  });

  document.getElementById('map-context-route')?.addEventListener('click', () => {
    mapContextMenu?.classList.remove('active');
    if (!mapContextLocation) return;
    const loc = mapContextLocation;
    mapContextLocation = null;
    const place = { lon: loc.lon, lat: loc.lat, name: 'Pobieranie adresu...', display_name: `${loc.lat.toFixed(5)}, ${loc.lon.toFixed(5)}` };
    const pt = openInlineRoutePlannerFromStart(place);
    reverseGeocodeInlinePoint(pt);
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

  document.getElementById('btn-toggle-route-planner')?.addEventListener('click', (e) => {
    e.stopPropagation();
    closeInlineRoutePlanner();
  });

  document.getElementById('btn-search-open-planner')?.addEventListener('click', (e) => {
    e.stopPropagation();
    if (routePlannerPanel?.classList.contains('active')) closeInlineRoutePlanner();
    else openEmptyRoutePlanner();
  });

  btnRouteStartNav?.addEventListener('click', () => {
    events.emit(EVENTS.NAV_START, { simulate: false });
  });

  btnRouteSimNav?.addEventListener('click', () => {
    events.emit(EVENTS.NAV_START, { simulate: true });
  });

  btnRouteGoogleMaps?.addEventListener('click', () => {
    if (lastCalculatedPlannedRoute?.isAuto) {
      if (routePlannerStats) routePlannerStats.textContent = 'Trasa automatyczna jest zoptymalizowana pod eksport GPX (1:1). Użyj przycisku "Pobierz GPX (1:1)".';
      return;
    }
    const url = getGoogleMapsUrl();
    if (!url) {
      if (routePlannerStats) routePlannerStats.textContent = 'Wybierz co najmniej 2 punkty trasy z prawidłowymi współrzędnymi.';
      return;
    }
    window.open(url, '_blank', 'noopener,noreferrer');
  });

  btnCopyGoogleUrl?.addEventListener('click', () => {
    const url = routeGoogleUrl?.value || getGoogleMapsUrl();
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
    try {
      text = navigator.clipboard?.readText ? await navigator.clipboard.readText() : window.prompt('Wklej link do trasy Google Maps:') || '';
    } catch {
      text = window.prompt('Wklej link do trasy Google Maps:') || '';
    }
    if (!text.trim()) {
      setImportFeedback('Schowek jest pusty. Skopiuj link do trasy w Google Maps.', true);
      return;
    }
    loadRouteFromGoogleMapsUrl(text.trim());
  });

  document.getElementById('btn-route-download-gpx')?.addEventListener('click', () => {
    const data = getPlannedRouteData();
    if (!data) {
      if (routePlannerStats) routePlannerStats.textContent = 'Zaplanuj najpierw trasę, aby pobrać plik GPX.';
      return;
    }
    const wptsXml = data.stops.map((st, idx) =>
      `  <wpt lat="${st.lat.toFixed(6)}" lon="${st.lon.toFixed(6)}"><name>Punkt ${idx + 1}: ${escapeXml(st.name)}</name></wpt>`
    ).join('\n');
    const trkptsXml = data.points.map((pt) =>
      `      <trkpt lat="${pt.lat.toFixed(6)}" lon="${pt.lon.toFixed(6)}"><time>${escapeXml(pt.timestamp)}</time></trkpt>`
    ).join('\n');
    const gpx = `<?xml version="1.0" encoding="UTF-8"?>\n<gpx version="1.1" creator="NNAPER Route Planner" xmlns="http://www.topografix.com/GPX/1/1">\n  <metadata><name>Zaplanowana trasa NNAPER (${data.distanceKm.toFixed(1)} km)</name><time>${new Date().toISOString()}</time></metadata>\n${wptsXml ? `${wptsXml}\n` : ''}  <trk><name>Trasa NNAPER (${data.distanceKm.toFixed(1)} km, ${data.durationMin} min)</name><trkseg>\n${trkptsXml}\n    </trkseg></trk>\n</gpx>`;
    const blob = new Blob([gpx], { type: 'application/gpx+xml;charset=utf-8' });
    const url = URL.createObjectURL(blob);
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
      routePlannerStops?.querySelectorAll('.route-point-suggestions').forEach((box) => { box.innerHTML = ''; });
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

  setupAdvancedRouteControlsUI();

  events.on(EVENTS.ROUTE_DESTINATION_SELECTED, openInlineRoutePlanner);
  events.on(EVENTS.ROUTE_LOAD_GOOGLE_URL, loadRouteFromGoogleMapsUrl);
  events.on(EVENTS.ROUTE_OPEN_EMPTY, openEmptyRoutePlanner);
  events.on(EVENTS.ROUTE_CLOSE, closeInlineRoutePlanner);
  events.on(EVENTS.PROFILE_CHANGED, syncAvoidanceFromStorage);

  const storedDest = readJSON('nnaper-route-destination', null);
  if (storedDest) {
    removeKey('nnaper-route-destination');
    openInlineRoutePlanner(storedDest);
  }

  return {
    openInlineRoutePlanner,
    openEmptyRoutePlanner,
    closeInlineRoutePlanner,
    loadRouteFromGoogleMapsUrl,
    getActiveRouteForNavigation,
    recalculateFromCurrentPosition
  };
}
