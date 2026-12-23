import {
  computePolygonAreaSqMeters,
  computePolylineDistanceMeters,
  formatAreaPL,
  formatDistancePL,
  formatLatLon,
  haversineMeters
} from '../../core/geo.js';

const SRC_POLY = 'nnaper-measure-polygon';
const SRC_LINES = 'nnaper-measure-lines';
const SRC_POINTS = 'nnaper-measure-points';
const SRC_LABELS = 'nnaper-measure-labels';

const LAYER_POLY_FILL = 'nnaper-measure-poly-fill';
const LAYER_CLOSE_LINE = 'nnaper-measure-close-line';
const LAYER_LINE_CASING = 'nnaper-measure-line-casing';
const LAYER_LINE = 'nnaper-measure-line';
const LAYER_POINTS = 'nnaper-measure-points-layer';
const LAYER_LABELS = 'nnaper-measure-labels-layer';

function emptyFC() {
  return { type: 'FeatureCollection', features: [] };
}

export function initMeasureManager(map) {
  if (!map) {
    return {
      isActive: () => false,
      toggle: () => {},
      enable: () => {},
      disable: () => {}
    };
  }

  let active = false;
  let points = []; // Array of [lng, lat]
  let copyTimer = null;

  const hud = document.createElement('div');
  hud.id = 'measure-hud';
  hud.className = 'measure-hud hidden';
  hud.setAttribute('role', 'region');
  hud.setAttribute('aria-label', 'Miarka odległości i powierzchni');
  hud.innerHTML = `
    <div class="measure-hud-metrics">
      <span class="measure-hud-badge">MIARKA</span>
      <span id="measure-hud-status" class="measure-hud-text">Klikaj na mapie, aby mierzyć odległość i powierzchnię</span>
    </div>
    <div class="measure-hud-actions">
      <button type="button" id="btn-measure-undo" class="measure-hud-btn" title="Cofnij ostatni punkt (Backspace)" disabled>Cofnij</button>
      <button type="button" id="btn-measure-copy" class="measure-hud-btn" title="Skopiuj wynik pomiaru" disabled>Kopiuj</button>
      <button type="button" id="btn-measure-clear" class="measure-hud-btn" title="Wyczyść pomiar" disabled>Wyczyść</button>
      <button type="button" id="btn-measure-close" class="measure-hud-btn measure-hud-close" title="Zamknij miarkę (Esc)" aria-label="Zamknij miarkę">×</button>
    </div>
  `;
  document.body.appendChild(hud);

  const statusEl = hud.querySelector('#measure-hud-status');
  const btnUndo = hud.querySelector('#btn-measure-undo');
  const btnCopy = hud.querySelector('#btn-measure-copy');
  const btnClear = hud.querySelector('#btn-measure-clear');
  const btnClose = hud.querySelector('#btn-measure-close');

  function ensureLayers() {
    if (!map.isStyleLoaded()) return false;

    if (!map.getSource(SRC_POLY)) {
      map.addSource(SRC_POLY, { type: 'geojson', data: emptyFC() });
    }
    if (!map.getSource(SRC_LINES)) {
      map.addSource(SRC_LINES, { type: 'geojson', data: emptyFC() });
    }
    if (!map.getSource(SRC_POINTS)) {
      map.addSource(SRC_POINTS, { type: 'geojson', data: emptyFC() });
    }
    if (!map.getSource(SRC_LABELS)) {
      map.addSource(SRC_LABELS, { type: 'geojson', data: emptyFC() });
    }

    if (!map.getLayer(LAYER_POLY_FILL)) {
      map.addLayer({
        id: LAYER_POLY_FILL,
        type: 'fill',
        source: SRC_POLY,
        paint: {
          'fill-color': '#38bdf8',
          'fill-opacity': 0.16
        }
      });
    }

    if (!map.getLayer(LAYER_CLOSE_LINE)) {
      map.addLayer({
        id: LAYER_CLOSE_LINE,
        type: 'line',
        source: SRC_LINES,
        filter: ['==', ['get', 'kind'], 'closing'],
        paint: {
          'line-color': '#38bdf8',
          'line-width': 2,
          'line-opacity': 0.7,
          'line-dasharray': [2, 2]
        }
      });
    }

    if (!map.getLayer(LAYER_LINE_CASING)) {
      map.addLayer({
        id: LAYER_LINE_CASING,
        type: 'line',
        source: SRC_LINES,
        filter: ['==', ['get', 'kind'], 'main'],
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: {
          'line-color': '#0f172a',
          'line-width': 5.5,
          'line-opacity': 0.8
        }
      });
    }

    if (!map.getLayer(LAYER_LINE)) {
      map.addLayer({
        id: LAYER_LINE,
        type: 'line',
        source: SRC_LINES,
        filter: ['==', ['get', 'kind'], 'main'],
        layout: { 'line-join': 'round', 'line-cap': 'round' },
        paint: {
          'line-color': '#38bdf8',
          'line-width': 3
        }
      });
    }

    if (!map.getLayer(LAYER_POINTS)) {
      map.addLayer({
        id: LAYER_POINTS,
        type: 'circle',
        source: SRC_POINTS,
        paint: {
          'circle-radius': ['case', ['==', ['get', 'index'], 0], 6, 5],
          'circle-color': ['case', ['==', ['get', 'index'], 0], '#10b981', '#38bdf8'],
          'circle-stroke-color': '#ffffff',
          'circle-stroke-width': 2
        }
      });
    }

    if (!map.getLayer(LAYER_LABELS)) {
      map.addLayer({
        id: LAYER_LABELS,
        type: 'symbol',
        source: SRC_LABELS,
        layout: {
          'text-field': ['get', 'label'],
          'text-font': ['Overpass Regular'],
          'text-size': 11,
          'text-offset': [0, -0.9],
          'text-allow-overlap': true
        },
        paint: {
          'text-color': '#f8fafc',
          'text-halo-color': '#0f172a',
          'text-halo-width': 2
        }
      });
    }

    return true;
  }

  function updateHud() {
    const n = points.length;
    if (btnUndo) btnUndo.disabled = n === 0;
    if (btnClear) btnClear.disabled = n === 0;
    if (btnCopy) btnCopy.disabled = n === 0;

    if (!statusEl) return;
    if (n === 0) {
      statusEl.textContent = 'Klikaj na mapie, aby mierzyć odległość i powierzchnię';
      return;
    }
    if (n === 1) {
      statusEl.textContent = `Punkt startowy: ${formatLatLon(points[0][1], points[0][0], 5)} — dodaj kolejny punkt`;
      return;
    }
    const distM = computePolylineDistanceMeters(points);
    const parts = [`Dystans: ${formatDistancePL(distM)}`];
    if (n >= 3) {
      const areaSqM = computePolygonAreaSqMeters(points);
      const perimeterM = distM + haversineMeters(
        points[n - 1][1], points[n - 1][0],
        points[0][1], points[0][0]
      );
      parts.push(`Obwód: ${formatDistancePL(perimeterM)}`);
      parts.push(`Powierzchnia: ${formatAreaPL(areaSqM)}`);
    }
    parts.push(`Pkt: ${n}`);
    statusEl.textContent = parts.join('  •  ');
  }

  function renderOverlay() {
    updateHud();
    if (!ensureLayers()) return;

    const polySrc = map.getSource(SRC_POLY);
    const linesSrc = map.getSource(SRC_LINES);
    const pointsSrc = map.getSource(SRC_POINTS);
    const labelsSrc = map.getSource(SRC_LABELS);

    const pointFeatures = points.map((coord, idx) => ({
      type: 'Feature',
      geometry: { type: 'Point', coordinates: coord },
      properties: { index: idx }
    }));

    const lineFeatures = [];
    const labelFeatures = [];
    if (points.length >= 2) {
      lineFeatures.push({
        type: 'Feature',
        geometry: { type: 'LineString', coordinates: points },
        properties: { kind: 'main' }
      });
      for (let i = 1; i < points.length; i++) {
        const a = points[i - 1];
        const b = points[i];
        const segDist = haversineMeters(a[1], a[0], b[1], b[0]);
        labelFeatures.push({
          type: 'Feature',
          geometry: {
            type: 'Point',
            coordinates: [(a[0] + b[0]) * 0.5, (a[1] + b[1]) * 0.5]
          },
          properties: { label: formatDistancePL(segDist) }
        });
      }
    }

    const polyFeatures = [];
    if (points.length >= 3) {
      const ring = [...points, points[0]];
      polyFeatures.push({
        type: 'Feature',
        geometry: { type: 'Polygon', coordinates: [ring] },
        properties: {}
      });
      lineFeatures.push({
        type: 'Feature',
        geometry: { type: 'LineString', coordinates: [points[points.length - 1], points[0]] },
        properties: { kind: 'closing' }
      });
    }

    polySrc?.setData({ type: 'FeatureCollection', features: polyFeatures });
    linesSrc?.setData({ type: 'FeatureCollection', features: lineFeatures });
    pointsSrc?.setData({ type: 'FeatureCollection', features: pointFeatures });
    labelsSrc?.setData({ type: 'FeatureCollection', features: labelFeatures });
  }

  function syncControlButton() {
    const ctrlBtn = document.getElementById('btn-map-measure-control');
    if (ctrlBtn) {
      ctrlBtn.classList.toggle('active', active);
      ctrlBtn.setAttribute('aria-pressed', active ? 'true' : 'false');
    }
  }

  function enable() {
    if (active) return;
    active = true;
    document.body.classList.add('measure-mode');
    hud.classList.remove('hidden');
    map.getCanvas().style.cursor = 'crosshair';
    syncControlButton();
    renderOverlay();
  }

  function disable() {
    if (!active) return;
    active = false;
    points = [];
    document.body.classList.remove('measure-mode');
    hud.classList.add('hidden');
    map.getCanvas().style.cursor = '';
    syncControlButton();
    renderOverlay();
  }

  function toggle() {
    if (active) disable();
    else enable();
  }

  function undoLastPoint() {
    if (!active || points.length === 0) return;
    points.pop();
    renderOverlay();
  }

  function clearPoints() {
    points = [];
    renderOverlay();
  }

  async function copySummary() {
    if (points.length === 0) return;
    const distM = computePolylineDistanceMeters(points);
    const lines = [`Pomiar NNAPER (${points.length} pkt)`];
    if (points.length >= 2) lines.push(`Dystans: ${formatDistancePL(distM)}`);
    if (points.length >= 3) {
      const areaSqM = computePolygonAreaSqMeters(points);
      lines.push(`Powierzchnia: ${formatAreaPL(areaSqM)}`);
    }
    points.forEach((p, idx) => {
      lines.push(`${idx + 1}. ${p[1].toFixed(6)}, ${p[0].toFixed(6)}`);
    });
    try {
      await navigator.clipboard.writeText(lines.join('\n'));
      if (btnCopy) {
        const orig = btnCopy.textContent;
        btnCopy.textContent = 'Skopiowano!';
        clearTimeout(copyTimer);
        copyTimer = setTimeout(() => {
          btnCopy.textContent = orig;
        }, 1600);
      }
    } catch {
      // Clipboard API unavailable in non-secure context
    }
  }

  btnUndo?.addEventListener('click', undoLastPoint);
  btnClear?.addEventListener('click', clearPoints);
  btnCopy?.addEventListener('click', copySummary);
  btnClose?.addEventListener('click', disable);

  map.on('click', (e) => {
    if (!active) return;
    points.push([e.lngLat.lng, e.lngLat.lat]);
    renderOverlay();
  });

  map.on('styledata', () => {
    if (active && points.length > 0) {
      renderOverlay();
    }
  });

  document.addEventListener('keydown', (e) => {
    if (!active) return;
    const tag = String(e.target?.tagName || '').toLowerCase();
    if (tag === 'input' || tag === 'textarea' || e.target?.isContentEditable) return;
    if (e.key === 'Escape') {
      disable();
    } else if (e.key === 'Backspace' || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z')) {
      e.preventDefault();
      undoLastPoint();
    }
  });

  return {
    isActive: () => active,
    toggle,
    enable,
    disable
  };
}
