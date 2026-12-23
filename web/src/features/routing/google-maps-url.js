import { haversineMeters } from '../../core/geo.js';

export function parseCoordPair(str) {
  if (!str) return null;
  const cleaned = String(str).trim();
  const match = cleaned.match(/^([-+]?\d{1,2}(?:\.\d+)?)\s*,\s*([-+]?\d{1,3}(?:\.\d+)?)$/);
  if (!match) return null;
  const lat = parseFloat(match[1]);
  const lon = parseFloat(match[2]);
  if (!Number.isFinite(lat) || !Number.isFinite(lon)) return null;
  if (lat < -90 || lat > 90 || lon < -180 || lon > 180) return null;
  return { lat, lon };
}

export function parseGoogleMapsRouteUrl(rawInput) {
  if (!rawInput || typeof rawInput !== 'string') return [];
  let input = rawInput.trim();

  const urlMatch = input.match(/(https?:\/\/[^\s]+|google\.[a-z.]+\/maps\/[^\s]+|[0-9.-]+,[0-9.-]+(?:\/[0-9.-]+,[0-9.-]+)+)/i);
  if (urlMatch) {
    input = urlMatch[1];
  }

  try {
    input = decodeURIComponent(input);
  } catch {
    // keep raw
  }

  if (input.includes('origin=') || input.includes('destination=')) {
    try {
      const normalized = input.startsWith('http') ? input : `https://${input}`;
      const urlObj = new URL(normalized);
      const origin = urlObj.searchParams.get('origin');
      const destination = urlObj.searchParams.get('destination');
      const waypoints = urlObj.searchParams.get('waypoints');
      const list = [];
      if (origin) list.push(origin);
      if (waypoints) {
        waypoints.split('|').forEach((wp) => {
          if (wp.trim()) list.push(wp.trim());
        });
      }
      if (destination) list.push(destination);
      const parsed = list.map((item) => parseCoordPair(item)).filter(Boolean);
      if (parsed.length >= 2) return parsed;
    } catch {
      // fall through to path parsing
    }
  }

  let pathPart = input;
  if (pathPart.includes('/dir/')) {
    pathPart = pathPart.split('/dir/')[1] || '';
  }

  pathPart = pathPart.split('?')[0].split('#')[0];
  const segments = pathPart.split('/').map((s) => s.trim()).filter(Boolean);
  const coords = [];
  for (const seg of segments) {
    if (seg.startsWith('@') || seg.startsWith('data=')) continue;
    const pair = parseCoordPair(seg);
    if (pair) coords.push(pair);
  }
  return coords;
}

function normalizePolylineCoords(rawCoords) {
  if (!Array.isArray(rawCoords)) return [];
  const out = [];
  for (const c of rawCoords) {
    if (!Array.isArray(c) || c.length < 2) continue;
    const lon = Number(c[0]);
    const lat = Number(c[1]);
    if (!Number.isFinite(lat) || !Number.isFinite(lon)) continue;
    if (out.length > 0) {
      const prev = out[out.length - 1];
      if (Math.abs(prev[0] - lon) < 1e-7 && Math.abs(prev[1] - lat) < 1e-7) continue;
    }
    out.push([lon, lat]);
  }
  return out;
}

function computeCumulativeMeters(coords) {
  const cum = [0];
  for (let i = 1; i < coords.length; i++) {
    const d = haversineMeters(coords[i - 1][1], coords[i - 1][0], coords[i][1], coords[i][0]);
    cum.push(cum[i - 1] + d);
  }
  return cum;
}

function sampleInteriorPolylineAnchors(coords, count) {
  if (count <= 0 || coords.length < 3) return [];
  const cum = computeCumulativeMeters(coords);
  const totalM = cum[cum.length - 1];
  if (totalM < 450) return [];

  const picked = [];
  let lastIdx = 0;
  for (let s = 1; s <= count; s++) {
    const targetM = (totalM * s) / (count + 1);
    let bestIdx = -1;
    let bestDiff = Infinity;
    for (let i = Math.max(1, lastIdx + 1); i < coords.length - 1; i++) {
      const diff = Math.abs(cum[i] - targetM);
      if (diff < bestDiff) {
        bestDiff = diff;
        bestIdx = i;
      }
    }
    if (bestIdx > lastIdx && bestIdx < coords.length - 1) {
      const pt = { lat: coords[bestIdx][1], lon: coords[bestIdx][0] };
      const distFromStart = cum[bestIdx];
      const distToEnd = totalM - cum[bestIdx];
      if (distFromStart >= 150 && distToEnd >= 150) {
        picked.push(pt);
        lastIdx = bestIdx;
      }
    }
  }
  return picked;
}

function splitCoordinatesIntoLegs(places, fullCoords) {
  if (places.length < 2 || fullCoords.length < 2) return [];
  const splitIndices = [0];
  let searchFrom = 0;
  for (let pIdx = 1; pIdx < places.length - 1; pIdx++) {
    const target = places[pIdx];
    let bestIdx = searchFrom;
    let bestDist = Infinity;
    for (let i = searchFrom; i < fullCoords.length; i++) {
      const d = haversineMeters(target.lat, target.lon, fullCoords[i][1], fullCoords[i][0]);
      if (d < bestDist) {
        bestDist = d;
        bestIdx = i;
      }
    }
    splitIndices.push(bestIdx);
    searchFrom = bestIdx;
  }
  splitIndices.push(fullCoords.length - 1);

  const legs = [];
  for (let i = 0; i < splitIndices.length - 1; i++) {
    const a = splitIndices[i];
    const b = Math.max(a + 1, splitIndices[i + 1]);
    legs.push(fullCoords.slice(a, b + 1));
  }
  return legs;
}

export function sampleRouteShapingPlaces(places, { coordinates, legs, maxPoints = 10 } = {}) {
  const validPlaces = Array.isArray(places)
    ? places
      .filter((p) => p && Number.isFinite(Number(p.lat)) && Number.isFinite(Number(p.lon)))
      .map((p) => ({ lat: Number(p.lat), lon: Number(p.lon) }))
    : [];

  const fullCoords = normalizePolylineCoords(coordinates);

  // Single-point or loop recreational auto-route: sample anchors evenly along full polyline including start & end
  if (validPlaces.length < 2 && fullCoords.length >= 2) {
    const start = { lat: fullCoords[0][1], lon: fullCoords[0][0] };
    const end = { lat: fullCoords[fullCoords.length - 1][1], lon: fullCoords[fullCoords.length - 1][0] };
    const interior = sampleInteriorPolylineAnchors(fullCoords, Math.max(0, maxPoints - 2));
    return [start, ...interior, end];
  }

  if (validPlaces.length < 2) return validPlaces;

  // If user already placed >= maxPoints explicit stops, preserve start, evenly-spaced user stops, and destination
  if (validPlaces.length >= maxPoints) {
    if (validPlaces.length === maxPoints) return validPlaces;
    const out = [validPlaces[0]];
    const innerSlots = Math.max(0, maxPoints - 2);
    for (let i = 1; i <= innerSlots; i++) {
      const idx = Math.round((i * (validPlaces.length - 1)) / (innerSlots + 1));
      out.push(validPlaces[Math.min(validPlaces.length - 2, Math.max(1, idx))]);
    }
    out.push(validPlaces[validPlaces.length - 1]);
    return out;
  }

  // Extract per-leg polylines if available so Google Maps follows exact detours/snapped streets
  let legPolylines = [];
  if (Array.isArray(legs) && legs.length === validPlaces.length - 1) {
    legPolylines = legs.map((l) => normalizePolylineCoords(l?.coordinates || l?.geometry?.coordinates));
  } else if (fullCoords.length >= 3) {
    legPolylines = splitCoordinatesIntoLegs(validPlaces, fullCoords);
  }

  if (legPolylines.length !== validPlaces.length - 1 || legPolylines.every((lp) => lp.length < 3)) {
    return validPlaces;
  }

  const budget = maxPoints - validPlaces.length;
  const legLengths = legPolylines.map((lp) => {
    const cum = computeCumulativeMeters(lp);
    return cum[cum.length - 1] || 0;
  });
  const legCaps = legLengths.map((lenM) => (lenM < 600 ? 0 : Math.min(budget, Math.floor(lenM / 600))));
  const totalEligibleLen = legLengths.reduce((acc, lenM, i) => (legCaps[i] > 0 ? acc + lenM : acc), 0);

  const alloc = new Array(legPolylines.length).fill(0);
  if (totalEligibleLen > 0 && budget > 0) {
    let used = 0;
    for (let i = 0; i < legPolylines.length; i++) {
      if (legCaps[i] <= 0) continue;
      const share = Math.min(legCaps[i], Math.floor((budget * legLengths[i]) / totalEligibleLen));
      alloc[i] = share;
      used += share;
    }
    // Distribute leftover budget slots to longest legs that still have capacity
    while (used < budget) {
      let bestLeg = -1;
      let bestScore = 0;
      for (let i = 0; i < legPolylines.length; i++) {
        if (alloc[i] >= legCaps[i]) continue;
        const gapM = legLengths[i] / (alloc[i] + 1);
        if (gapM > bestScore) {
          bestScore = gapM;
          bestLeg = i;
        }
      }
      if (bestLeg === -1) break;
      alloc[bestLeg]++;
      used++;
    }
  }

  const shaped = [];
  for (let i = 0; i < validPlaces.length - 1; i++) {
    shaped.push(validPlaces[i]);
    if (alloc[i] > 0) {
      const anchors = sampleInteriorPolylineAnchors(legPolylines[i], alloc[i]);
      shaped.push(...anchors);
    }
  }
  shaped.push(validPlaces[validPlaces.length - 1]);
  return shaped.slice(0, maxPoints);
}

export function buildGoogleMapsRouteUrl(places, options = null) {
  const maxPoints = Number(options?.maxPoints) > 1 ? Number(options.maxPoints) : 10;
  const hasGeometry = Boolean(
    options &&
    ((Array.isArray(options.coordinates) && options.coordinates.length >= 2) ||
      (Array.isArray(options.legs) && options.legs.length >= 1))
  );

  const resolvedPlaces = hasGeometry
    ? sampleRouteShapingPlaces(places, { coordinates: options.coordinates, legs: options.legs, maxPoints })
    : (Array.isArray(places)
      ? places
        .filter((p) => p && Number.isFinite(Number(p.lat)) && Number.isFinite(Number(p.lon)))
        .slice(0, maxPoints)
      : []);

  if (resolvedPlaces.length < 2) return null;
  const formatted = resolvedPlaces.map(
    (p) => `${parseFloat(Number(p.lat).toFixed(7))},${parseFloat(Number(p.lon).toFixed(7))}`
  );
  return `https://www.google.com/maps/dir/${formatted.join('/')}`;
}
