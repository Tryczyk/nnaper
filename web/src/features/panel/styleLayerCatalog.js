export const STATIC_LIVE_AND_ANALYSIS_LAYERS = [
  { id: 'nnaper-fog-fill-layer', label: 'Mgła wojny (wypełnienie)', group: 'Analizy', type: 'fill', defaultColor: '#060b17' },
  { id: 'nnaper-fog-edge-layer', label: 'Mgła wojny (krawędź)', group: 'Analizy', type: 'line', defaultColor: '#38bdf8' },
  { id: 'nnaper-heatmap-raster-layer', label: 'Heatmapa odkrywania', group: 'Analizy', type: 'raster', defaultColor: '#10b981' },
  { id: 'live-aircraft-layer', label: 'Live: Samoloty (ADS-B)', group: 'Centrum Live', type: 'symbol', defaultColor: '#38bdf8' },
  { id: 'live-airports-layer', label: 'Live: Lotniska', group: 'Centrum Live', type: 'symbol', defaultColor: '#bae6fd' },
  { id: 'live-ships-layer', label: 'Live: Statki (AIS)', group: 'Centrum Live', type: 'symbol', defaultColor: '#06b6d4' },
  { id: 'live-ports-layer', label: 'Live: Porty morskie', group: 'Centrum Live', type: 'symbol', defaultColor: '#a7f3d0' },
  { id: 'live-rail-layer', label: 'Live: Kolej PKP', group: 'Centrum Live', type: 'symbol', defaultColor: '#7dd3fc' },
  { id: 'live-transit-layer', label: 'Live: Autobusy GPS', group: 'Centrum Live', type: 'symbol', defaultColor: '#6ee7b7' },
  { id: 'live-virtual-layer', label: 'Live: Autobusy wirtualne', group: 'Centrum Live', type: 'symbol', defaultColor: '#fde68a' },
  { id: 'live-stops-layer', label: 'Live: Przystanki i Dworce', group: 'Centrum Live', type: 'circle', defaultColor: '#f59e0b' },
  { id: 'live-cameras-layer', label: 'Live: Kamery drogowe', group: 'Centrum Live', type: 'symbol', defaultColor: '#f97316' },
  { id: 'live-incidents-layer', label: 'Live: Utrudnienia drogowe', group: 'Centrum Live', type: 'symbol', defaultColor: '#ef4444' },
  { id: 'live-weather-layer', label: 'Live: Pogoda IMGW', group: 'Centrum Live', type: 'symbol', defaultColor: '#f8fafc' },
  { id: 'live-aqi-layer', label: 'Live: Jakość powietrza (AQI)', group: 'Centrum Live', type: 'circle', defaultColor: '#64748b', dataDriven: true },
  { id: 'live-hydro-layer', label: 'Live: Stany rzek (Hydro)', group: 'Centrum Live', type: 'circle', defaultColor: '#38bdf8', dataDriven: true },
  { id: 'live-sor-layer', label: 'Live: Kolejki SOR', group: 'Centrum Live', type: 'circle', defaultColor: '#10b981', dataDriven: true },
  { id: 'live-satellites-layer', label: 'Live: ISS i satelity', group: 'Centrum Live', type: 'symbol', defaultColor: '#f3e8ff' }
];

export function isTechnicalLayerId(lid) {
  if (!lid) return true;
  if (
    lid === 'bg' ||
    lid.startsWith('base-') ||
    lid.endsWith('-outline-line') ||
    lid.endsWith('-casing') ||
    lid.endsWith('-focus') ||
    lid.startsWith('global-') ||
    lid.startsWith('sat-') ||
    lid.startsWith('playback-') ||
    lid.startsWith('osm-traversed-') ||
    lid.startsWith('inline-') ||
    lid.startsWith('user-location-') ||
    lid.startsWith('discovery-')
  ) {
    return true;
  }
  return false;
}

export function buildStyleCatalog(map) {
  const byId = new Map();

  for (const item of STATIC_LIVE_AND_ANALYSIS_LAYERS) {
    byId.set(item.id, {
      ...item,
      activeOnMap: Boolean(map?.getLayer?.(item.id))
    });
  }

  const styleLayers = map?.getStyle?.()?.layers || [];
  for (const layer of styleLayers) {
    if (isTechnicalLayerId(layer.id) || byId.has(layer.id)) continue;
    const parts = layer.id.split('/');
    const group = parts.length > 1 ? parts[0].trim() : 'Mapa';
    const label = parts.length > 1 ? parts.slice(1).join(' / ').trim() : layer.id;
    const paint = layer.paint || {};
    const rawCol = paint['line-color'] || paint['fill-color'] || paint['circle-color'] || paint['text-color'];
    const defaultColor = typeof rawCol === 'string' && rawCol.startsWith('#') ? rawCol : '#38bdf8';
    byId.set(layer.id, {
      id: layer.id,
      label,
      group,
      type: layer.type || 'line',
      defaultColor,
      dataDriven: Array.isArray(rawCol),
      activeOnMap: true
    });
  }

  return Array.from(byId.values());
}
