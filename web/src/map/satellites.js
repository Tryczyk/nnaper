export function computeSubSatellitePoint(userLon, userLat, azimuthDeg, elevationDeg) {
  const R_E = 6371.0;
  const H_SAT = 20200.0;
  const R_SAT = R_E + H_SAT;

  const elRad = (Math.max(0.1, Number(elevationDeg) || 0) * Math.PI) / 180.0;
  const azRad = ((Number(azimuthDeg) || 0) * Math.PI) / 180.0;
  const latRad = (userLat * Math.PI) / 180.0;
  const lonRad = (userLon * Math.PI) / 180.0;

  const cosArg = (R_E / R_SAT) * Math.cos(elRad);
  const alpha = Math.acos(Math.min(1.0, Math.max(-1.0, cosArg)));
  const gamma = alpha - elRad;

  const sinLat2 = Math.sin(latRad) * Math.cos(gamma) + Math.cos(latRad) * Math.sin(gamma) * Math.cos(azRad);
  const lat2 = Math.asin(Math.min(1.0, Math.max(-1.0, sinLat2)));

  const y = Math.sin(azRad) * Math.sin(gamma) * Math.cos(latRad);
  const x = Math.cos(gamma) - Math.sin(latRad) * Math.sin(lat2);
  const lon2 = lonRad + Math.atan2(y, x);

  const satLat = (lat2 * 180.0) / Math.PI;
  const satLon = (((lon2 * 180.0) / Math.PI + 540.0) % 360.0) - 180.0;

  return { lon: satLon, lat: satLat };
}

export function ensureSatelliteLayers(map) {
  if (!map) return;

  if (!map.getSource('satellites-lines-source')) {
    map.addSource('satellites-lines-source', {
      type: 'geojson',
      data: { type: 'FeatureCollection', features: [] }
    });
  }

  if (!map.getSource('satellites-points-source')) {
    map.addSource('satellites-points-source', {
      type: 'geojson',
      data: { type: 'FeatureCollection', features: [] }
    });
  }

  if (!map.getLayer('playback-sat-lines')) {
    map.addLayer({
      id: 'playback-sat-lines',
      source: 'satellites-lines-source',
      type: 'line',
      paint: {
        'line-color': '#f59e0b',
        'line-width': 2.0,
        'line-dasharray': [3, 2]
      }
    });
  }

  if (!map.getLayer('playback-sat-points')) {
    map.addLayer({
      id: 'playback-sat-points',
      source: 'satellites-points-source',
      type: 'circle',
      paint: {
        'circle-color': '#f59e0b',
        'circle-radius': 5.5,
        'circle-stroke-width': 1.5,
        'circle-stroke-color': '#ffffff'
      }
    });
  }

  if (!map.getLayer('playback-sat-labels')) {
    map.addLayer({
      id: 'playback-sat-labels',
      source: 'satellites-points-source',
      type: 'symbol',
      layout: {
        'text-field': ['get', 'label'],
        'text-size': 11,
        'text-offset': [0, 1.2],
        'text-anchor': 'top',
        'text-font': ['Overpass Regular']
      },
      paint: {
        'text-color': '#fef08a',
        'text-halo-color': '#020617',
        'text-halo-width': 2
      }
    });
  }
}

export function clearSatelliteLayers(map) {
  if (!map) return;
  const empty = { type: 'FeatureCollection', features: [] };
  const linesSrc = map.getSource('satellites-lines-source');
  const ptsSrc = map.getSource('satellites-points-source');
  if (linesSrc) linesSrc.setData(empty);
  if (ptsSrc) ptsSrc.setData(empty);
}

export function renderSatellitesForPoint(map, point, sats, mode = 'local') {
  if (!map) return;
  ensureSatelliteLayers(map);
  if (mode === 'none' || !point || !Array.isArray(sats) || sats.length === 0) {
    clearSatelliteLayers(map);
    return;
  }

  const linesSrc = map.getSource('satellites-lines-source');
  const ptsSrc = map.getSource('satellites-points-source');
  if (!linesSrc || !ptsSrc) return;

  const lineFeatures = [];
  const pointFeatures = [];
  const pLon = point.lon;
  const pLat = point.lat;

  for (const sat of sats) {
    if (sat.azimuth === null || sat.azimuth === undefined) continue;
    let sLon;
    let sLat;
    if (mode === 'local') {
      const azRad = (sat.azimuth * Math.PI) / 180.0;
      const el = sat.elevation ?? 45;
      const dist = 0.045 * Math.cos((el * Math.PI) / 180.0);
      sLon = pLon + dist * Math.sin(azRad) * 1.5;
      sLat = pLat + dist * Math.cos(azRad);
    } else {
      const sub = computeSubSatellitePoint(pLon, pLat, sat.azimuth, sat.elevation || 0);
      sLon = sub.lon;
      sLat = sub.lat;
    }

    lineFeatures.push({
      type: 'Feature',
      geometry: { type: 'LineString', coordinates: [[pLon, pLat], [sLon, sLat]] }
    });
    pointFeatures.push({
      type: 'Feature',
      geometry: { type: 'Point', coordinates: [sLon, sLat] },
      properties: { label: `PRN ${sat.prn}\n${sat.elevation || 0}°` }
    });
  }

  linesSrc.setData({ type: 'FeatureCollection', features: lineFeatures });
  ptsSrc.setData({ type: 'FeatureCollection', features: pointFeatures });
}
