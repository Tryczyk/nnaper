export const NMEA_FILTER_STORAGE_KEY = 'nnaper_nmea_filters_config';

export const FILTER_PRESETS = Object.freeze({
  recommended: Object.freeze({
    enable_fix_quality: true,
    min_fix_quality: 1,
    enable_satellites: true,
    min_satellites: 4,
    enable_hdop: true,
    max_hdop: 5.0,
    enable_pdop: true,
    max_pdop: 6.0,
    enable_altitude: true,
    min_altitude: -50,
    max_altitude: 5000,
    enable_max_speed: true,
    max_speed_kmh: 250,
    require_valid_rmc: true
  }),
  bicycle: Object.freeze({
    enable_fix_quality: true,
    min_fix_quality: 1,
    enable_satellites: true,
    min_satellites: 4,
    enable_hdop: true,
    max_hdop: 4.0,
    enable_pdop: true,
    max_pdop: 5.0,
    enable_altitude: true,
    min_altitude: -50,
    max_altitude: 3000,
    enable_max_speed: true,
    max_speed_kmh: 50,
    require_valid_rmc: true
  }),
  aviation: Object.freeze({
    enable_fix_quality: true,
    min_fix_quality: 1,
    enable_satellites: true,
    min_satellites: 5,
    enable_hdop: true,
    max_hdop: 3.5,
    enable_pdop: true,
    max_pdop: 5.0,
    enable_altitude: true,
    min_altitude: -100,
    max_altitude: 15000,
    enable_max_speed: true,
    max_speed_kmh: 900,
    require_valid_rmc: true
  }),
  strict: Object.freeze({
    enable_fix_quality: true,
    min_fix_quality: 1,
    enable_satellites: true,
    min_satellites: 6,
    enable_hdop: true,
    max_hdop: 2.5,
    enable_pdop: true,
    max_pdop: 3.5,
    enable_altitude: true,
    min_altitude: -20,
    max_altitude: 3500,
    enable_max_speed: true,
    max_speed_kmh: 180,
    require_valid_rmc: true
  }),
  none: Object.freeze({
    enable_fix_quality: false,
    min_fix_quality: 0,
    enable_satellites: false,
    min_satellites: 0,
    enable_hdop: false,
    max_hdop: 99.0,
    enable_pdop: false,
    max_pdop: 99.0,
    enable_altitude: false,
    min_altitude: -1000,
    max_altitude: 20000,
    enable_max_speed: false,
    max_speed_kmh: 1500,
    require_valid_rmc: false
  })
});

export const DEFAULT_NMEA_FILTERS = FILTER_PRESETS.recommended;

export function detectMatchingPreset(d) {
  if (!d || typeof d !== 'object') return 'recommended';
  for (const [key, p] of Object.entries(FILTER_PRESETS)) {
    const matchEnables =
      Boolean(d.enable_fix_quality) === Boolean(p.enable_fix_quality) &&
      Boolean(d.enable_satellites) === Boolean(p.enable_satellites) &&
      Boolean(d.enable_hdop) === Boolean(p.enable_hdop) &&
      Boolean(d.enable_pdop) === Boolean(p.enable_pdop) &&
      Boolean(d.enable_altitude) === Boolean(p.enable_altitude) &&
      Boolean(d.enable_max_speed) === Boolean(p.enable_max_speed) &&
      Boolean(d.require_valid_rmc) === Boolean(p.require_valid_rmc);
    if (!matchEnables) continue;
    if (key === 'none') return 'none';
    if (
      Number(d.min_fix_quality) === Number(p.min_fix_quality) &&
      Number(d.min_satellites) === Number(p.min_satellites) &&
      Math.abs(Number(d.max_hdop) - Number(p.max_hdop)) < 0.05 &&
      Math.abs(Number(d.max_pdop) - Number(p.max_pdop)) < 0.05 &&
      Number(d.min_altitude) === Number(p.min_altitude) &&
      Number(d.max_altitude) === Number(p.max_altitude) &&
      Number(d.max_speed_kmh) === Number(p.max_speed_kmh)
    ) {
      return key;
    }
  }
  return 'custom';
}

export function buildNmeaFilterParams(filters) {
  const f = { ...DEFAULT_NMEA_FILTERS, ...(filters || {}) };
  const p = new URLSearchParams();
  p.set('enable_fix_quality', f.enable_fix_quality ? 'true' : 'false');
  if (Number.isFinite(Number(f.min_fix_quality))) p.set('min_fix_quality', String(f.min_fix_quality));
  p.set('enable_satellites', f.enable_satellites ? 'true' : 'false');
  if (Number.isFinite(Number(f.min_satellites))) p.set('min_satellites', String(f.min_satellites));
  p.set('enable_hdop', f.enable_hdop ? 'true' : 'false');
  if (Number.isFinite(Number(f.max_hdop))) p.set('max_hdop', String(f.max_hdop));
  p.set('enable_pdop', f.enable_pdop ? 'true' : 'false');
  if (Number.isFinite(Number(f.max_pdop))) p.set('max_pdop', String(f.max_pdop));
  p.set('enable_altitude', f.enable_altitude ? 'true' : 'false');
  if (Number.isFinite(Number(f.min_altitude))) p.set('min_altitude', String(f.min_altitude));
  if (Number.isFinite(Number(f.max_altitude))) p.set('max_altitude', String(f.max_altitude));
  p.set('enable_max_speed', f.enable_max_speed ? 'true' : 'false');
  if (Number.isFinite(Number(f.max_speed_kmh))) p.set('max_speed_kmh', String(f.max_speed_kmh));
  p.set('require_valid_rmc', f.require_valid_rmc ? 'true' : 'false');
  return p;
}

export function classifyFileBatchType(fileNames) {
  if (!Array.isArray(fileNames) || fileNames.length === 0) return { ok: false, kind: 'empty', error: 'Brak plików' };
  const kinds = new Set();
  for (const raw of fileNames) {
    const name = String(raw || '').toLowerCase();
    if (name.endsWith('.gpx')) kinds.add('gpx');
    else if (name.endsWith('.csv')) kinds.add('csv');
    else if (/\.(nmea|txt|log)$/.test(name)) kinds.add('nmea');
    else kinds.add('other');
  }
  if (kinds.size > 1) {
    return {
      ok: false,
      kind: 'mixed',
      error: 'Nie można łączyć w jednej paczce plików różnych formatów (.gpx, .csv, .nmea/.txt/.log). Wgraj każdy format osobno.'
    };
  }
  const [kind] = kinds;
  return { ok: true, kind, error: '' };
}
