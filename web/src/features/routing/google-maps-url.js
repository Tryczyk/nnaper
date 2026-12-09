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

export function buildGoogleMapsRouteUrl(places) {
  if (!Array.isArray(places)) return null;
  const validCoords = places
    .filter((p) => p && Number.isFinite(Number(p.lat)) && Number.isFinite(Number(p.lon)))
    .slice(0, 10)
    .map((p) => `${parseFloat(Number(p.lat).toFixed(7))},${parseFloat(Number(p.lon).toFixed(7))}`);
  if (validCoords.length < 2) return null;
  return `https://www.google.com/maps/dir/${validCoords.join('/')}`;
}
