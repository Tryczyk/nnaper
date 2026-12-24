import { apiJson } from '../../core/api.js';
import { renderInto } from '../../core/react-root.jsx';
import { emptyFC, LIVE_LAYERS, removeLayerAndSource, setGeoJSON } from './live-layers-setup.js';
import { PassItem, SatellitePasses } from './live-satellite-passes.jsx';
import { buildLiveTable } from './live-popups.js';

const TICK_MS = 2000;
const TRACK = { sourceId: 'live-satellite-track-src', layerId: 'live-satellite-track-line' };
const MAX_LISTED_PASSES = 8;

/** Pozycje liczy przeglądarka z orbit CelesTrak; biblioteka orbit ładuje się dopiero po włączeniu warstwy. */
export function createSatellitesController({ map, state, ensureLayer, isMapStyleReady, onCount, passesEl }) {
  let math = null;
  let satellites = [];
  let timer = null;
  let trackId = null;
  let trackAt = 0;
  let observer = null;
  let view = { busy: false, error: '', place: '', passes: null };

  async function load() {
    const [mod, data] = await Promise.all([import('./satellite-math.js'), apiJson('/api/live/satellites', { skipAuthEvent: true })]);
    math = mod;
    satellites = mod.parseSatellites(data.satellites);
  }

  function drawTrack(now) {
    const sat = satellites.find((s) => s.id === trackId);
    if (!sat || !isMapStyleReady()) return;
    if (!map.getSource(TRACK.sourceId)) {
      map.addSource(TRACK.sourceId, { type: 'geojson', data: emptyFC() });
      const before = map.getLayer(LIVE_LAYERS.satellites.layerId) ? LIVE_LAYERS.satellites.layerId : undefined;
      map.addLayer({ id: TRACK.layerId, type: 'line', source: TRACK.sourceId, layout: { 'line-join': 'round' }, paint: { 'line-color': '#c084fc', 'line-width': 2, 'line-dasharray': [3, 2], 'line-opacity': 0.85 } }, before);
      trackAt = 0;
    }
    if (now - trackAt < 60_000) return;
    trackAt = now;
    setGeoJSON(map, TRACK.sourceId, { type: 'Feature', properties: {}, geometry: math.groundTrack(sat.rec, new Date(now)) });
  }

  function draw() {
    if (!state.satellites || !math) return;
    ensureLayer('satellites');
    const now = new Date();
    const features = [];
    for (const sat of satellites) {
      const p = math.positionAt(sat.rec, now);
      if (!p) continue;
      features.push({
        type: 'Feature',
        geometry: { type: 'Point', coordinates: [p.lon, p.lat] },
        properties: { id: sat.id, name: sat.name, station: sat.station, altitude_km: Math.round(p.altitudeKm), speed_kmh: Math.round(p.speedKmh) }
      });
    }
    setGeoJSON(map, LIVE_LAYERS.satellites.sourceId, { type: 'FeatureCollection', features });
    onCount(features.length);
    drawTrack(now.getTime());
  }

  async function refresh() {
    await load();
    if (!state.satellites) return;
    trackId ??= satellites.find((s) => s.station)?.id ?? null;
    draw();
    clearInterval(timer);
    timer = setInterval(() => { if (!document.hidden) draw(); }, TICK_MS);
  }

  function disable() {
    clearInterval(timer);
    timer = null;
    trackId = null;
    removeLayerAndSource(map, TRACK.layerId, TRACK.sourceId);
  }

  const passesFor = (sats) => sats
    .flatMap((s) => math.findPasses(s.rec, observer, new Date()).map((p) => ({ ...p, name: s.name })))
    .sort((a, b) => a.start - b.start);

  function update(patch) {
    view = { ...view, ...patch };
    if (passesEl) renderInto(passesEl, <SatellitePasses {...view} onLocate={locate} />);
  }

  const currentPosition = () => new Promise((resolve) => {
    if (!navigator.geolocation) { resolve(null); return; }
    navigator.geolocation.getCurrentPosition(
      (pos) => resolve({ lat: pos.coords.latitude, lon: pos.coords.longitude, place: 'Twoja lokalizacja' }),
      () => resolve(null),
      { timeout: 8000, maximumAge: 600_000 }
    );
  });

  async function locate() {
    update({ busy: true, error: '' });
    try {
      const [pos] = await Promise.all([currentPosition(), satellites.length ? null : load()]);
      const c = map.getCenter();
      observer = pos || { lat: c.lat, lon: c.lng, place: 'środek mapy (brak dostępu do lokalizacji)' };
      const all = passesFor(satellites.filter((s) => s.station));
      // Najpierw widoczne gołym okiem, potem reszta; na liście w kolejności czasu.
      const chosen = new Set([...all.filter((p) => p.visibleFrom), ...all.filter((p) => !p.visibleFrom)].slice(0, MAX_LISTED_PASSES));
      update({ busy: false, place: observer.place, passes: all.filter((p) => chosen.has(p)) });
    } catch (err) {
      update({ busy: false, error: err?.message || 'Nie udało się pobrać danych orbit.' });
    }
  }

  function buildPopup(props) {
    const id = Number(props.id);
    if (trackId !== id) { trackId = id; trackAt = 0; draw(); }
    const box = document.createElement('div');
    box.className = 'poi-click-card';
    const cat = document.createElement('div');
    cat.className = 'poi-click-cat';
    cat.textContent = props.station ? 'Stacja kosmiczna' : 'Jasny satelita';
    const title = document.createElement('div');
    title.className = 'poi-click-title';
    title.textContent = props.name;
    box.append(cat, title, buildLiveTable([
      ['Wysokość', `${Number(props.altitude_km).toLocaleString('pl-PL')} km`],
      ['Prędkość', `${Number(props.speed_kmh).toLocaleString('pl-PL')} km/h`],
      ['Numer NORAD', id],
      ['Orbita', 'CelesTrak']
    ]));
    const sat = satellites.find((s) => s.id === id);
    if (observer && sat) {
      const next = passesFor([sat]);
      const list = document.createElement('div');
      const pass = next.find((p) => p.visibleFrom) || next[0];
      renderInto(list, pass
        ? <ul className="sat-pass-list"><PassItem pass={{ ...pass, name: '' }} /></ul>
        : <div className="live-hint-text">W ciągu 48 godzin nie przeleci nad Tobą.</div>);
      box.appendChild(list);
    }
    return box;
  }

  update({});
  return { refresh, disable, buildPopup };
}
