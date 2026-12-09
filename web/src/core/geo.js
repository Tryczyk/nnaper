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
