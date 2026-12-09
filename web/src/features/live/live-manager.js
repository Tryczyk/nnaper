import maplibregl from 'maplibre-gl';
import { absoluteApiUrl, apiFetch, apiUrl } from '../../core/api.js';
import { sanitizeHttpUrl, showToast } from '../../core/dom.js';
import { formatLatLon } from '../../core/geo.js';
import {
  computeAircraftRadiusNmFromBounds,
  formatAgePL,
  formatAltitude,
  formatHeading,
  formatRadarTime,
  formatSpeedWithKnots,
  formatVerticalRate,
  translateAISNavStatusPL,
  translateAISShipTypePL
} from './live-helpers.js';
import { registerLiveMapIcons } from './live-icons.js';

const EMPTY_FC = { type: 'FeatureCollection', features: [] };

const LIVE_LAYERS = {
  aircraft: { sourceId: 'live-aircraft-src', layerId: 'live-aircraft-layer', pollMs: 10000 },
  ships: { sourceId: 'live-ships-src', layerId: 'live-ships-layer', pollMs: 25000 },
  cameras: { sourceId: 'live-cameras-src', layerId: 'live-cameras-layer', pollMs: 180000 },
  incidents: { sourceId: 'live-incidents-src', layerId: 'live-incidents-layer', pollMs: 180000 },
  radar: { sourceId: 'live-radar-src', layerId: 'live-radar-layer', pollMs: 300000 }
};

export function initLiveManager(map, { isStyleStudioOpen } = {}) {
  if (!map) return null;

  const state = {
    aircraft: false,
    ships: false,
    cameras: false,
    incidents: false,
    radar: false
  };

  const counts = {
    aircraft: 0,
    ships: 0,
    cameras: 0,
    incidents: 0,
    radarTime: 0
  };

  const timers = {};
  const aborters = {};
  let moveEndDebounce = null;
  let shipDetailAborter = null;
  let shipCountDebounce = null;

  const popup = new maplibregl.Popup({
    closeButton: true,
    closeOnClick: true,
    maxWidth: '340px',
    offset: 12,
    className: 'nnaper-poi-click-popup live-telemetry-popup'
  });

  const statusPill = document.getElementById('live-status-pill');

  function updateStatusPill() {
    if (!statusPill) return;
    const parts = [];
    if (state.aircraft) parts.push(`Samoloty: ${counts.aircraft}`);
    if (state.ships) parts.push(`Statki: ${counts.ships}`);
    if (state.cameras) parts.push(`Kamery: ${counts.cameras}`);
    if (state.incidents) parts.push(`Utrudnienia: ${counts.incidents}`);
    if (state.radar) parts.push(`Radar: ${formatRadarTime(counts.radarTime)}`);
    if (parts.length === 0) {
      statusPill.style.display = 'none';
      statusPill.textContent = '';
    } else {
      statusPill.style.display = 'flex';
      statusPill.textContent = `LIVE · ${parts.join('  |  ')}`;
    }
  }

  function setButtonUI(key, active) {
    const btn = document.getElementById(`btn-live-${key}`);
    if (!btn) return;
    btn.classList.toggle('active', active);
    btn.setAttribute('aria-pressed', active ? 'true' : 'false');
  }

  function ensureShipTilesLayer() {
    registerLiveMapIcons(map);
    const cfg = LIVE_LAYERS.ships;
    if (!map.getSource(cfg.sourceId)) {
      map.addSource(cfg.sourceId, {
        type: 'vector',
        tiles: [absoluteApiUrl('/api/live/ships/tiles/{z}/{x}/{y}.pbf')],
        minzoom: 0,
        maxzoom: 14,
        attribution: 'Statki AIS: Open Waters AIS / AISHub / Digitraffic'
      });
    }
    if (!map.getLayer(cfg.layerId)) {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        'source-layer': 'vessels',
        layout: {
          'icon-image': 'icon-live-ship',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 3, 0.36, 6, 0.52, 9, 0.75, 13, 1.0],
          'icon-rotate': ['coalesce', ['get', 'hdg'], ['get', 'heading'], ['get', 'cog'], 0],
          'icon-rotation-alignment': 'map',
          'icon-allow-overlap': true,
          'text-field': ['step', ['zoom'], '', 10, ['coalesce', ['get', 'name'], '']],
          'text-size': 10,
          'text-offset': [0, 1.35],
          'text-anchor': 'top',
          'text-font': ['Open Sans Regular'],
          'text-optional': true
        },
        paint: {
          'icon-opacity': ['interpolate', ['linear'], ['coalesce', ['get', 'age_s'], 0], 0, 1.0, 1800, 0.92, 7200, 0.72],
          'text-color': '#bbf7d0',
          'text-halo-color': '#090d16',
          'text-halo-width': 1.5
        }
      });
    }
  }

  function removeShipTilesLayer() {
    const cfg = LIVE_LAYERS.ships;
    try {
      if (map.getLayer(cfg.layerId)) map.removeLayer(cfg.layerId);
      if (map.getSource(cfg.sourceId)) map.removeSource(cfg.sourceId);
    } catch {
      // ignore if style is not ready
    }
  }

  function updateRenderedShipCount() {
    if (!state.ships || !map.getLayer(LIVE_LAYERS.ships.layerId)) return;
    try {
      const feats = map.queryRenderedFeatures({ layers: [LIVE_LAYERS.ships.layerId] });
      const seen = new Set();
      for (const f of feats) {
        const key = f.properties?.mmsi ?? f.id;
        if (key !== undefined && key !== null) seen.add(String(key));
      }
      if (seen.size !== counts.ships) {
        counts.ships = seen.size;
        updateStatusPill();
      }
    } catch {
      // ignore transient style reload states
    }
  }

  function scheduleShipCountUpdate() {
    if (!state.ships) return;
    clearTimeout(shipCountDebounce);
    shipCountDebounce = setTimeout(updateRenderedShipCount, 180);
  }

  function ensureVectorLayer(key) {
    if (key === 'ships') {
      ensureShipTilesLayer();
      return;
    }
    registerLiveMapIcons(map);
    const cfg = LIVE_LAYERS[key];
    if (!map.getSource(cfg.sourceId)) {
      map.addSource(cfg.sourceId, { type: 'geojson', data: EMPTY_FC });
    }
    if (map.getLayer(cfg.layerId)) return;

    if (key === 'aircraft') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-aircraft',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 4, 0.55, 8, 0.78, 12, 1.0],
          'icon-rotate': ['coalesce', ['get', 'heading'], 0],
          'icon-rotation-alignment': 'map',
          'icon-allow-overlap': true,
          'text-field': ['step', ['zoom'], '', 8, ['get', 'callsign']],
          'text-size': 10,
          'text-offset': [0, 1.4],
          'text-anchor': 'top',
          'text-font': ['Open Sans Regular'],
          'text-optional': true
        },
        paint: {
          'text-color': '#e0f2fe',
          'text-halo-color': '#090d16',
          'text-halo-width': 1.5
        }
      });
    } else if (key === 'cameras') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-camera',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.55, 10, 0.85, 14, 1.05],
          'icon-allow-overlap': true,
          'icon-pitch-alignment': 'viewport'
        }
      });
    } else if (key === 'incidents') {
      map.addLayer({
        id: cfg.layerId,
        type: 'symbol',
        source: cfg.sourceId,
        layout: {
          'icon-image': 'icon-live-incident',
          'icon-size': ['interpolate', ['linear'], ['zoom'], 5, 0.58, 10, 0.85, 14, 1.05],
          'icon-allow-overlap': true,
          'icon-pitch-alignment': 'viewport'
        }
      });
    }
  }

  function removeRadarLayer() {
    const cfg = LIVE_LAYERS.radar;
    try {
      if (map.getLayer(cfg.layerId)) map.removeLayer(cfg.layerId);
      if (map.getSource(cfg.sourceId)) map.removeSource(cfg.sourceId);
    } catch {
      // ignore if style is not ready
    }
  }

  function setRadarLayer(tileUrl, maxZoom = 7, tileSize = 512) {
    removeRadarLayer();
    if (!tileUrl) return;
    const cfg = LIVE_LAYERS.radar;
    const beforeId = map.getLayer('Drogi/Autostrady i ekspresówki')
      ? 'Drogi/Autostrady i ekspresówki'
      : undefined;
    map.addSource(cfg.sourceId, {
      type: 'raster',
      tiles: [tileUrl],
      tileSize: Number(tileSize) || 512,
      minzoom: 0,
      maxzoom: Math.min(7, Number(maxZoom) || 7),
      attribution: 'Radar opadów: RainViewer'
    });
    map.addLayer(
      {
        id: cfg.layerId,
        type: 'raster',
        source: cfg.sourceId,
        paint: {
          'raster-opacity': 0.62,
          'raster-fade-duration': 200,
          'raster-resampling': 'linear'
        }
      },
      beforeId
    );
  }

  function currentBBoxParam() {
    const b = map.getBounds();
    return [
      b.getWest().toFixed(4),
      b.getSouth().toFixed(4),
      b.getEast().toFixed(4),
      b.getNorth().toFixed(4)
    ].join(',');
  }

  async function refreshFeed(key, { silent = true } = {}) {
    if (!state[key]) return;
    if (document.visibilityState === 'hidden') return;

    if (aborters[key]) {
      try { aborters[key].abort(); } catch {}
    }
    const ctrl = new AbortController();
    aborters[key] = ctrl;

    try {
      if (key === 'radar') {
        const res = await apiFetch('/api/live/radar', { signal: ctrl.signal, skipAuthEvent: true });
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        if (!state.radar) return;
        counts.radarTime = data.latest_time || 0;
        setRadarLayer(data.latest_tile_url, data.maxzoom || 7, data.tile_size || 512);
        updateStatusPill();
        return;
      }

      if (key === 'ships') {
        ensureShipTilesLayer();
        const src = map.getSource(LIVE_LAYERS.ships.sourceId);
        if (src && typeof src.setTiles === 'function') {
          src.setTiles([absoluteApiUrl(`/api/live/ships/tiles/{z}/{x}/{y}.pbf?_t=${Date.now()}`)]);
        }
        scheduleShipCountUpdate();
        return;
      }

      ensureVectorLayer(key);
      let path = '';
      if (key === 'aircraft') {
        const center = map.getCenter();
        const distNm = computeAircraftRadiusNmFromBounds(map.getBounds());
        path = `/api/live/aircraft?lat=${center.lat.toFixed(4)}&lon=${center.lng.toFixed(4)}&dist_nm=${distNm}`;
      } else if (key === 'cameras') {
        path = `/api/live/cameras?bbox=${encodeURIComponent(currentBBoxParam())}`;
      } else if (key === 'incidents') {
        path = `/api/live/incidents?bbox=${encodeURIComponent(currentBBoxParam())}`;
      }

      const res = await apiFetch(path, { signal: ctrl.signal, skipAuthEvent: true });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const fc = await res.json();
      if (!state[key]) return;

      const src = map.getSource(LIVE_LAYERS[key].sourceId);
      if (src) src.setData(fc && Array.isArray(fc.features) ? fc : EMPTY_FC);
      counts[key] = Array.isArray(fc?.features) ? fc.features.length : 0;
      updateStatusPill();
    } catch (err) {
      if (err?.name === 'AbortError') return;
      if (!silent) {
        showToast(`Nie udało się odświeżyć warstwy na żywo (${key}).`);
      }
    }
  }

  function stopFeed(key) {
    state[key] = false;
    setButtonUI(key, false);
    if (timers[key]) {
      clearInterval(timers[key]);
      timers[key] = null;
    }
    if (aborters[key]) {
      try { aborters[key].abort(); } catch {}
      aborters[key] = null;
    }
    if (key === 'radar') {
      removeRadarLayer();
      counts.radarTime = 0;
    } else if (key === 'ships') {
      removeShipTilesLayer();
      counts.ships = 0;
    } else {
      counts[key] = 0;
      const src = map.getSource(LIVE_LAYERS[key].sourceId);
      if (src) src.setData(EMPTY_FC);
      if (map.getLayer(LIVE_LAYERS[key].layerId)) {
        map.setLayoutProperty(LIVE_LAYERS[key].layerId, 'visibility', 'none');
      }
    }
    updateStatusPill();
  }

  function startFeed(key) {
    state[key] = true;
    setButtonUI(key, true);
    if (key === 'ships') {
      ensureShipTilesLayer();
      scheduleShipCountUpdate();
    } else if (key !== 'radar') {
      ensureVectorLayer(key);
      if (map.getLayer(LIVE_LAYERS[key].layerId)) {
        map.setLayoutProperty(LIVE_LAYERS[key].layerId, 'visibility', 'visible');
      }
    }
    if (key !== 'ships') {
      refreshFeed(key, { silent: false });
    }
    if (timers[key]) clearInterval(timers[key]);
    timers[key] = setInterval(() => refreshFeed(key, { silent: true }), LIVE_LAYERS[key].pollMs);
    updateStatusPill();
  }

  function toggleFeed(key) {
    if (!LIVE_LAYERS[key]) return;
    if (state[key]) stopFeed(key);
    else startFeed(key);
  }

  // Bind UI buttons inside #group-live-layers
  Object.keys(LIVE_LAYERS).forEach((key) => {
    const btn = document.getElementById(`btn-live-${key}`);
    btn?.addEventListener('click', () => toggleFeed(key));
  });

  // Refresh viewport-scoped live layers when user pans/zooms map
  map.on('moveend', () => {
    if (state.ships) scheduleShipCountUpdate();
    const activeViewportFeeds = ['aircraft', 'cameras', 'incidents'].filter((k) => state[k]);
    if (activeViewportFeeds.length === 0) return;
    clearTimeout(moveEndDebounce);
    moveEndDebounce = setTimeout(() => {
      activeViewportFeeds.forEach((k) => refreshFeed(k, { silent: true }));
    }, 450);
  });

  map.on('sourcedata', (e) => {
    if (state.ships && e.sourceId === LIVE_LAYERS.ships.sourceId && e.isSourceLoaded) {
      scheduleShipCountUpdate();
    }
  });

  map.on('idle', () => {
    if (state.ships) updateRenderedShipCount();
  });

  // Refresh immediately when browser tab returns to foreground
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') {
      Object.keys(LIVE_LAYERS).forEach((k) => {
        if (state[k]) refreshFeed(k, { silent: true });
      });
    }
  });

  // Build safe DOM popup for clicked Live entities
  function buildLiveTable(rows) {
    const table = document.createElement('table');
    table.className = 'poi-click-table';
    for (const [k, v] of rows) {
      if (v === undefined || v === null || v === '') continue;
      const tr = table.insertRow();
      const tdK = tr.insertCell();
      tdK.className = 'poi-click-key';
      tdK.textContent = `${k}:`;
      const tdV = tr.insertCell();
      tdV.className = 'poi-click-val';
      tdV.textContent = String(v);
    }
    return table;
  }

  function buildAircraftPopup(props, coords) {
    const box = document.createElement('div');
    box.className = 'poi-click-card';
    const cat = document.createElement('div');
    cat.className = 'poi-click-cat';
    cat.textContent = 'Samolot na żywo (ADS-B)';
    const title = document.createElement('div');
    title.className = 'poi-click-title';
    title.textContent = props.callsign || props.icao || 'Statek powietrzny';
    box.append(cat, title, buildLiveTable([
      ['Rejestracja / Typ', [props.registration, props.aircraft_type].filter(Boolean).join(' · ')],
      ['ICAO Hex', props.icao],
      ['Wysokość', formatAltitude(props.altitude_m, props.altitude_ft, props.on_ground)],
      ['Prędkość', formatSpeedWithKnots(props.speed_kmh, props.speed_kt)],
      ['Kurs', formatHeading(props.heading)],
      ['Wznoszenie / Zniżanie', formatVerticalRate(props.vertical_rate_fpm)],
      ['Squawk', props.squawk],
      ['Pozycja', formatLatLon(coords[1], coords[0], 4)],
      ['Źródło', props.source || 'ADS-B']
    ]));
    return box;
  }

  function buildShipRows(props, coords) {
    const sogKt = props.speed_kt ?? props.sog;
    const speedKmh = props.speed_kmh ?? (Number.isFinite(Number(sogKt)) ? Number(sogKt) * 1.852 : undefined);
    const hdg = props.heading ?? props.hdg ?? props.cog;
    const lengthM = props.length_m ?? props.length;
    const beamM = props.beam_m ?? props.beam;
    const dims = Number(lengthM) > 0 && Number(beamM) > 0
      ? `${Math.round(Number(lengthM))} m × ${Math.round(Number(beamM))} m`
      : Number(lengthM) > 0
        ? `${Math.round(Number(lengthM))} m`
        : '';
    const navLabel = typeof props.nav_status === 'string' && Number.isNaN(Number(props.nav_status))
      ? props.nav_status
      : translateAISNavStatusPL(props.nav_status);
    const sourceLabel = props.source
      ? (String(props.source).toLowerCase().includes('open waters') || String(props.source).toLowerCase().includes('digitraffic')
        ? String(props.source)
        : `Open Waters AIS (${props.source})`)
      : 'Open Waters AIS';

    return [
      ['MMSI / Wywołanie', [props.mmsi, props.callsign].filter(Boolean).join(' · ')],
      ['Bandera / IMO', [props.flag, Number(props.imo) > 0 ? `IMO ${props.imo}` : ''].filter(Boolean).join(' · ')],
      ['Cel podróży', props.destination],
      ['ETA', props.eta],
      ['Okolica', props.near],
      ['Prędkość (SOG)', Number.isFinite(Number(sogKt)) ? formatSpeedWithKnots(speedKmh, sogKt) : ''],
      ['Kurs (HDG / COG)', Number.isFinite(Number(hdg)) ? formatHeading(hdg) : ''],
      ['Wymiary', dims],
      ['Zanurzenie', Number(props.draught_m) > 0 ? `${props.draught_m} m` : ''],
      ['Status', navLabel],
      ['Ostatni sygnał', props.age_s !== undefined ? formatAgePL(props.age_s) : ''],
      ['Pozycja', formatLatLon(coords[1], coords[0], 4)],
      ['Źródło', sourceLabel]
    ];
  }

  function buildShipPopup(props, coords) {
    const box = document.createElement('div');
    box.className = 'poi-click-card';
    const cat = document.createElement('div');
    cat.className = 'poi-click-cat';
    cat.textContent = props.ship_type_label || translateAISShipTypePL(props.ship_type ?? props.type);
    const title = document.createElement('div');
    title.className = 'poi-click-title';
    title.textContent = props.name || `MMSI ${props.mmsi}`;
    const tableWrap = document.createElement('div');
    tableWrap.appendChild(buildLiveTable(buildShipRows(props, coords)));
    box.append(cat, title, tableWrap);

    const mmsi = Number(props.mmsi);
    if (Number.isInteger(mmsi) && mmsi >= 1000000) {
      if (shipDetailAborter) {
        try { shipDetailAborter.abort(); } catch {}
      }
      const ctrl = new AbortController();
      shipDetailAborter = ctrl;
      apiFetch(`/api/live/ships/vessel/${mmsi}`, { signal: ctrl.signal, skipAuthEvent: true })
        .then((res) => (res.ok ? res.json() : null))
        .then((detail) => {
          if (!detail || ctrl.signal.aborted) return;
          const merged = { ...props, ...detail };
          if (merged.ship_type_label) cat.textContent = merged.ship_type_label;
          if (merged.name) title.textContent = merged.name;
          tableWrap.replaceChildren(buildLiveTable(buildShipRows(merged, coords)));
        })
        .catch(() => {});
    }

    return box;
  }

  function buildCameraPopup(props, coords) {
    const box = document.createElement('div');
    box.className = 'poi-click-card live-camera-card';
    const cat = document.createElement('div');
    cat.className = 'poi-click-cat';
    cat.textContent = 'Kamera drogowa na żywo';
    const title = document.createElement('div');
    title.className = 'poi-click-title';
    title.textContent = props.name || 'Kamera drogowa';
    box.append(cat, title);

    if (props.snapshot_url) {
      const frameWrap = document.createElement('div');
      frameWrap.className = 'live-cam-frame-wrap';
      const img = document.createElement('img');
      img.className = 'live-cam-img';
      img.alt = props.name || 'Podgląd z kamery';
      const statusMsg = document.createElement('div');
      statusMsg.className = 'live-cam-status';
      statusMsg.textContent = 'Ładowanie klatki...';

      const loadSnap = () => {
        statusMsg.style.display = 'block';
        statusMsg.textContent = 'Ładowanie klatki...';
        img.style.display = 'none';
        const sep = String(props.snapshot_url).includes('?') ? '&' : '?';
        img.src = `${apiUrl(props.snapshot_url)}${sep}_t=${Date.now()}`;
      };
      img.addEventListener('load', () => {
        statusMsg.style.display = 'none';
        img.style.display = 'block';
      });
      img.addEventListener('error', () => {
        img.style.display = 'none';
        statusMsg.style.display = 'block';
        statusMsg.textContent = 'Klatka chwilowo niedostępna dla tej kamery.';
      });
      loadSnap();
      frameWrap.append(img, statusMsg);
      box.appendChild(frameWrap);

      const refreshBtn = document.createElement('button');
      refreshBtn.type = 'button';
      refreshBtn.className = 'route-action-btn live-cam-refresh-btn';
      refreshBtn.textContent = 'Odśwież obraz';
      refreshBtn.addEventListener('click', loadSnap);
      box.appendChild(refreshBtn);
    }

    if (props.external_url) {
      const safe = sanitizeHttpUrl(props.external_url);
      if (safe) {
        const link = document.createElement('a');
        link.href = safe;
        link.target = '_blank';
        link.rel = 'noopener noreferrer';
        link.className = 'poi-click-link';
        link.style.display = 'inline-block';
        link.style.marginBottom = '6px';
        link.textContent = 'Otwórz podgląd zewnętrzny ↗';
        box.appendChild(link);
      }
    }

    box.appendChild(buildLiveTable([
      ['Droga / Lokalizacja', props.road],
      ['Aktualizacja', props.updated_at],
      ['Pozycja', formatLatLon(coords[1], coords[0], 5)],
      ['Źródło', props.source || 'Open Data']
    ]));
    return box;
  }

  function buildIncidentPopup(props, coords) {
    const box = document.createElement('div');
    box.className = 'poi-click-card';
    const cat = document.createElement('div');
    cat.className = 'poi-click-cat';
    cat.textContent =
      props.category === 'roadworks'
        ? 'Roboty drogowe (Na żywo)'
        : props.category === 'transit'
          ? 'Komunikat komunikacyjny (Na żywo)'
          : 'Utrudnienie drogowe (Na żywo)';
    const title = document.createElement('div');
    title.className = 'poi-click-title';
    title.textContent = props.title || 'Zdarzenie drogowe';
    box.append(cat, title);

    if (props.description) {
      const desc = document.createElement('div');
      desc.className = 'live-incident-desc';
      desc.textContent = String(props.description);
      box.appendChild(desc);
    }

    box.appendChild(buildLiveTable([
      ['Droga', props.road],
      ['Odcinek', props.subtitle],
      ['Pozycja', formatLatLon(coords[1], coords[0], 5)],
      ['Źródło', props.source || 'Open Data']
    ]));
    return box;
  }

  map.on('click', (e) => {
    const routePlanner = document.getElementById('route-planner-panel');
    if (routePlanner && routePlanner.classList.contains('active')) return;
    if (document.body.classList.contains('playback-mode')) return;
    if (isStyleStudioOpen?.()) return;

    const activeLayers = ['aircraft', 'ships', 'cameras', 'incidents']
      .filter((k) => state[k] && map.getLayer(LIVE_LAYERS[k].layerId))
      .map((k) => LIVE_LAYERS[k].layerId);
    if (activeLayers.length === 0) return;

    const bbox = [[e.point.x - 10, e.point.y - 10], [e.point.x + 10, e.point.y + 10]];
    const feats = map.queryRenderedFeatures(bbox, { layers: activeLayers });
    if (!feats || feats.length === 0) return;

    const f = feats[0];
    const props = f.properties || {};
    const coords = f.geometry?.type === 'Point' ? f.geometry.coordinates : [e.lngLat.lng, e.lngLat.lat];

    let dom = null;
    if (f.layer.id === LIVE_LAYERS.aircraft.layerId) dom = buildAircraftPopup(props, coords);
    else if (f.layer.id === LIVE_LAYERS.ships.layerId) dom = buildShipPopup(props, coords);
    else if (f.layer.id === LIVE_LAYERS.cameras.layerId) dom = buildCameraPopup(props, coords);
    else if (f.layer.id === LIVE_LAYERS.incidents.layerId) dom = buildIncidentPopup(props, coords);

    if (dom) {
      popup.setLngLat(coords).setDOMContent(dom).addTo(map);
    }
  });

  popup.on('close', () => {
    if (shipDetailAborter) {
      try { shipDetailAborter.abort(); } catch {}
      shipDetailAborter = null;
    }
  });

  window.addEventListener('pagehide', () => {
    clearTimeout(moveEndDebounce);
    clearTimeout(shipCountDebounce);
    if (shipDetailAborter) {
      try { shipDetailAborter.abort(); } catch {}
    }
    Object.keys(LIVE_LAYERS).forEach((k) => {
      if (timers[k]) clearInterval(timers[k]);
      if (aborters[k]) {
        try { aborters[k].abort(); } catch {}
      }
    });
  });

  return {
    toggleFeed,
    startFeed,
    stopFeed,
    getState: () => ({ ...state })
  };
}
