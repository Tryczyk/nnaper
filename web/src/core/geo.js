export const MONTH_NAMES = Object.freeze({
  '01': 'Styczeń',
  '02': 'Luty',
  '03': 'Marzec',
  '04': 'Kwiecień',
  '05': 'Maj',
  '06': 'Czerwiec',
  '07': 'Lipiec',
  '08': 'Sierpień',
  '09': 'Wrzesień',
  '10': 'Październik',
  '11': 'Listopad',
  '12': 'Grudzień'
});

const EARTH_RADIUS_M = 6371000.0;

export function haversineMeters(lat1, lon1, lat2, lon2) {
  if (lat1 === lat2 && lon1 === lon2) return 0;
  const dLat = ((lat2 - lat1) * Math.PI) / 180.0;
  const dLon = ((lon2 - lon1) * Math.PI) / 180.0;
  const sinLat = Math.sin(dLat / 2);
  const sinLon = Math.sin(dLon / 2);
  const aRaw =
    sinLat * sinLat +
    Math.cos((lat1 * Math.PI) / 180.0) *
      Math.cos((lat2 * Math.PI) / 180.0) *
      sinLon *
      sinLon;
  const a = Math.max(0, Math.min(1, aRaw));
  return EARTH_RADIUS_M * 2 * Math.atan2(Math.sqrt(a), Math.sqrt(1 - a));
}

export function haversineKm(lat1, lon1, lat2, lon2) {
  return haversineMeters(lat1, lon1, lat2, lon2) / 1000.0;
}

export function formatCoord(value, isLat, decimals = 4) {
  const num = Number(value);
  if (!Number.isFinite(num)) return '--';
  const hemi = isLat ? (num >= 0 ? 'N' : 'S') : (num >= 0 ? 'E' : 'W');
  return `${Math.abs(num).toFixed(decimals)}°${hemi}`;
}

export function formatLatLon(lat, lon, decimals = 5) {
  if (!Number.isFinite(Number(lat)) || !Number.isFinite(Number(lon))) return '--';
  return `${formatCoord(lat, true, decimals)}, ${formatCoord(lon, false, decimals)}`;
}

export function computePolylineDistanceMeters(coords) {
  if (!Array.isArray(coords) || coords.length < 2) return 0;
  let total = 0;
  for (let i = 1; i < coords.length; i++) {
    const prev = coords[i - 1];
    const curr = coords[i];
    if (!Array.isArray(prev) || !Array.isArray(curr) || prev.length < 2 || curr.length < 2) continue;
    total += haversineMeters(Number(prev[1]), Number(prev[0]), Number(curr[1]), Number(curr[0]));
  }
  return total;
}

export function computePolygonAreaSqMeters(coords) {
  if (!Array.isArray(coords) || coords.length < 3) return 0;
  const pts = coords.filter((p) => Array.isArray(p) && p.length >= 2 && Number.isFinite(Number(p[0])) && Number.isFinite(Number(p[1])));
  if (pts.length < 3) return 0;
  const toRad = Math.PI / 180.0;
  let total = 0;
  const n = pts.length;
  for (let i = 0; i < n; i++) {
    const p1 = pts[(i - 1 + n) % n];
    const p2 = pts[i];
    const p3 = pts[(i + 1) % n];
    let dLon = (Number(p3[0]) - Number(p1[0])) * toRad;
    if (dLon > Math.PI) dLon -= 2 * Math.PI;
    if (dLon < -Math.PI) dLon += 2 * Math.PI;
    total += dLon * Math.sin(Number(p2[1]) * toRad);
  }
  return Math.abs(total) * (EARTH_RADIUS_M * EARTH_RADIUS_M) * 0.5;
}

export function formatDistancePL(meters) {
  const m = Number(meters);
  if (!Number.isFinite(m) || m < 0) return '--';
  if (m < 1000) return `${Math.round(m)} m`;
  const km = m / 1000;
  const decimals = km < 10 ? 2 : 1;
  return `${km.toFixed(decimals).replace('.', ',')} km`;
}

export function formatAreaPL(sqMeters) {
  const area = Number(sqMeters);
  if (!Number.isFinite(area) || area < 0) return '--';
  if (area < 10000) return `${Math.round(area)} m²`;
  if (area < 1000000) return `${(area / 10000).toFixed(2).replace('.', ',')} ha`;
  return `${(area / 1000000).toFixed(2).replace('.', ',')} km²`;
}

export function parseMapHash(hashStr) {
  if (typeof hashStr !== 'string') return null;
  const clean = hashStr.trim().replace(/^#\/?/, '');
  if (!clean) return null;
  const parts = clean.split('/');
  if (parts.length < 3 || parts.length > 5) return null;
  const zoom = Number(parts[0]);
  const lat = Number(parts[1]);
  const lng = Number(parts[2]);
  const bearing = parts.length >= 4 ? Number(parts[3]) : 0;
  const pitch = parts.length >= 5 ? Number(parts[4]) : 0;
  if (
    !Number.isFinite(zoom) || zoom < 0.5 || zoom > 22 ||
    !Number.isFinite(lat) || lat < -85.05 || lat > 85.05 ||
    !Number.isFinite(lng) || lng < -180 || lng > 180 ||
    !Number.isFinite(bearing) || bearing < -360 || bearing > 360 ||
    !Number.isFinite(pitch) || pitch < 0 || pitch > 85
  ) {
    return null;
  }
  return { zoom, lat, lng, bearing, pitch };
}

export function formatMapHash({ zoom, lat, lng, bearing = 0, pitch = 0 } = {}) {
  const z = Number(zoom);
  const la = Number(lat);
  const ln = Number(lng);
  if (!Number.isFinite(z) || !Number.isFinite(la) || !Number.isFinite(ln)) return '';
  const precision = z >= 12 ? 5 : z >= 8 ? 4 : 3;
  const b = Number.isFinite(Number(bearing)) ? Math.round(Number(bearing)) : 0;
  const p = Number.isFinite(Number(pitch)) ? Math.round(Number(pitch)) : 0;
  let hash = `#${z.toFixed(2)}/${la.toFixed(precision)}/${ln.toFixed(precision)}`;
  if (p > 0) {
    hash += `/${b}/${p}`;
  } else if (b !== 0) {
    hash += `/${b}`;
  }
  return hash;
}

export function sanitizeDatesTree(raw) {
  const clean = {};
  if (!raw || typeof raw !== 'object') return clean;
  Object.keys(raw).forEach((y) => {
    if (/^\d{4}$/.test(y) && raw[y] && typeof raw[y] === 'object') {
      clean[y] = {};
      Object.keys(raw[y]).forEach((m) => {
        const mPadded = String(m).padStart(2, '0');
        const mNum = Number(mPadded);
        if (/^\d{2}$/.test(mPadded) && mNum >= 1 && mNum <= 12 && Array.isArray(raw[y][m])) {
          const daysClean = raw[y][m]
            .map((d) => String(d).padStart(2, '0'))
            .filter((d) => {
              const dNum = Number(d);
              return /^\d{2}$/.test(d) && dNum >= 1 && dNum <= 31;
            });
          if (daysClean.length > 0) {
            clean[y][mPadded] = Array.from(new Set(daysClean)).sort().reverse();
          }
        }
      });
      if (Object.keys(clean[y]).length === 0) {
        delete clean[y];
      }
    }
  });
  return clean;
}

export function escapeXml(value) {
  return String(value == null ? '' : value)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&apos;');
}

const FORMULA_PREFIX_RE = /^[=+\-@\t\r]/;

export function sanitizeCsvCell(value) {
  if (value === null || value === undefined) return '';
  if (typeof value === 'number') {
    return Number.isFinite(value) ? String(value) : '';
  }
  let str = String(value);
  const trimmed = str.trim();
  const isPureNumber = trimmed !== '' && !Number.isNaN(Number(trimmed)) && Number.isFinite(Number(trimmed));
  if (!isPureNumber && FORMULA_PREFIX_RE.test(str)) {
    str = `'${str}`;
  }
  if (/[",\r\n]/.test(str)) {
    return `"${str.replace(/"/g, '""')}"`;
  }
  return str;
}

export function createBoundedMap(maxSize = 200) {
  const map = new Map();
  return {
    has(key) {
      return map.has(key);
    },
    get(key) {
      if (!map.has(key)) return undefined;
      const val = map.get(key);
      map.delete(key);
      map.set(key, val);
      return val;
    },
    set(key, val) {
      if (map.has(key)) map.delete(key);
      map.set(key, val);
      while (map.size > maxSize) {
        const firstKey = map.keys().next().value;
        map.delete(firstKey);
      }
    },
    clear() {
      map.clear();
    },
    get size() {
      return map.size;
    }
  };
}
