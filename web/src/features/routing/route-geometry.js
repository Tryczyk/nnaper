import { escapeXml } from '../../core/geo.js';

export const ROUTE_SEGMENT_COLORS = [
  '#0284c7', '#f97316', '#10b981', '#ec4899', '#8b5cf6',
  '#eab308', '#06b6d4', '#ef4444', '#84cc16', '#d946ef',
  '#3b82f6', '#f59e0b', '#14b8a6', '#fb7185', '#22c55e',
  '#a855f7', '#0ea5e9', '#e11d48', '#16a34a', '#fdba74'
];

export function createCirclePolygon(lon, lat, radiusM, steps = 36) {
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

export function inlineRoutePlaceLabel(place) {
  if (!place) return 'Nieznane miejsce';
  if (place.display_name) return place.display_name;
  const street = place.street || place.road || place.pedestrian;
  const num = place.housenumber || place.house_number;
  const streetAddr = street ? `${street}${num ? ` ${num}` : ''}` : '';
  return [streetAddr, place.city || place.town || place.village, place.state, place.country].filter(Boolean).join(', ') || place.name || 'Nieznane miejsce';
}

export function parseInlinePhotonFeature(feature) {
  const props = feature?.properties || {};
  const coords = feature?.geometry?.coordinates;
  if (!Array.isArray(coords) || coords.length < 2) return null;
  return { ...props, display_name: inlineRoutePlaceLabel(props), lon: coords[0], lat: coords[1] };
}

export function assignPointColor(point, prevPoint = null, nextPoint = null, seqRef = { value: 0 }) {
  if (!point) return ROUTE_SEGMENT_COLORS[0];
  if (point.color) return point.color;
  const prevColor = prevPoint?.color || null;
  const nextColor = nextPoint?.color || null;
  for (let i = 0; i < ROUTE_SEGMENT_COLORS.length; i++) {
    const candidate = ROUTE_SEGMENT_COLORS[seqRef.value % ROUTE_SEGMENT_COLORS.length];
    seqRef.value++;
    if (candidate !== prevColor && candidate !== nextColor) {
      point.color = candidate;
      return candidate;
    }
  }
  point.color = ROUTE_SEGMENT_COLORS[0];
  return point.color;
}

export function normalizePointTypes(points) {
  if (!Array.isArray(points)) return;
  points.forEach((entry, idx) => {
    entry.type = idx === 0 ? 'start' : idx === points.length - 1 ? 'destination' : 'stop';
  });
}

export function buildPlannedRouteGpx(data) {
  if (!data || !Array.isArray(data.points) || data.points.length < 2) return '';
  const wptsXml = (data.stops || []).map((st, idx) =>
    `  <wpt lat="${Number(st.lat).toFixed(6)}" lon="${Number(st.lon).toFixed(6)}"><name>Punkt ${idx + 1}: ${escapeXml(st.name)}</name></wpt>`
  ).join('\n');
  const trkptsXml = data.points.map((pt) =>
    `      <trkpt lat="${Number(pt.lat).toFixed(6)}" lon="${Number(pt.lon).toFixed(6)}"><time>${escapeXml(pt.timestamp)}</time></trkpt>`
  ).join('\n');
  return `<?xml version="1.0" encoding="UTF-8"?>\n<gpx version="1.1" creator="NNAPER Route Planner" xmlns="http://www.topografix.com/GPX/1/1">\n  <metadata><name>Zaplanowana trasa NNAPER (${Number(data.distanceKm || 0).toFixed(1)} km)</name><time>${new Date().toISOString()}</time></metadata>\n${wptsXml ? `${wptsXml}\n` : ''}  <trk><name>Trasa NNAPER (${Number(data.distanceKm || 0).toFixed(1)} km, ${Number(data.durationMin || 0)} min)</name><trkseg>\n${trkptsXml}\n    </trkseg></trk>\n</gpx>`;
}

export function extractPlannedRouteExportData(lastRoute, inlinePoints) {
  if (!lastRoute?.segmentRoutes?.length) return null;
  const dense = [];
  const now = Date.now();
  let idx = 0;
  for (const seg of lastRoute.segmentRoutes) {
    for (const [lon, lat] of seg.geometry?.coordinates || []) {
      dense.push({ lat: Number(lat), lon: Number(lon), timestamp: new Date(now + idx++ * 1000).toISOString() });
    }
  }
  if (dense.length < 2) return null;
  const stops = lastRoute.isAuto
    ? []
    : (inlinePoints || []).filter((p) => p?.place).map((p) => ({
        lat: Number(p.place.lat), lon: Number(p.place.lon), name: inlineRoutePlaceLabel(p.place)
      }));
  return {
    points: dense,
    stops,
    distanceKm: (lastRoute.distance || 0) / 1000,
    durationMin: Math.round((lastRoute.duration || 0) / 60)
  };
}
