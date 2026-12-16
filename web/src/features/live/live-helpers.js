/**
 * Pure formatting & calculation helpers for Live layers (ADS-B aircraft, AIS ships,
 * live cameras, road incidents, rain radar) and trip fuel/cost estimation.
 */

export function formatAltitude(altM, altFt, onGround) {
  if (onGround) return 'Na ziemi';
  const m = Number(altM);
  const ft = Number(altFt);
  if (!Number.isFinite(m) && !Number.isFinite(ft)) return '--';
  const mVal = Number.isFinite(m) ? Math.round(m) : Math.round(ft * 0.3048);
  const ftVal = Number.isFinite(ft) ? Math.round(ft) : Math.round(m * 3.28084);
  return `${mVal.toLocaleString('pl-PL')} m (${ftVal.toLocaleString('pl-PL')} ft)`;
}

export function formatSpeedWithKnots(speedKmh, speedKt) {
  const kmh = Number(speedKmh);
  const kt = Number(speedKt);
  if (!Number.isFinite(kmh) && !Number.isFinite(kt)) return '--';
  const kVal = Number.isFinite(kmh) ? Math.round(kmh) : Math.round(kt * 1.852);
  const nVal = Number.isFinite(kt) ? kt.toFixed(1) : (kmh / 1.852).toFixed(1);
  return `${kVal} km/h (${nVal} kt)`;
}

export function formatVerticalRate(fpm) {
  const v = Number(fpm);
  if (!Number.isFinite(v) || Math.abs(v) < 25) return 'Poziomy lot (0 ft/min)';
  const sign = v > 0 ? '+' : '';
  return `${sign}${Math.round(v)} ft/min`;
}

export function formatHeading(deg) {
  const d = Number(deg);
  if (!Number.isFinite(d)) return '--';
  const norm = ((d % 360) + 360) % 360;
  const dirs = ['N', 'NE', 'E', 'SE', 'S', 'SW', 'W', 'NW'];
  const compass = dirs[Math.round(norm / 45) % 8];
  return `${Math.round(norm)}° (${compass})`;
}

export function formatRadarTime(unixSec) {
  const t = Number(unixSec);
  if (!Number.isFinite(t) || t <= 0) return '--:--';
  const d = new Date(t * 1000);
  return d.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
}

export function computeTripFuelEstimate(distanceKm, litersPer100Km, pricePerLiter) {
  const dist = Math.max(0, Number(distanceKm) || 0);
  const burn = Math.max(0, Math.min(50, Number(litersPer100Km) || 0));
  const price = Math.max(0, Math.min(30, Number(pricePerLiter) || 0));
  const liters = (dist * burn) / 100;
  const cost = liters * price;
  return {
    liters: Math.round(liters * 10) / 10,
    cost: Math.round(cost * 100) / 100
  };
}

export function computeAircraftRadiusNmFromBounds(bounds) {
  if (!bounds || typeof bounds.getNorth !== 'function') return 100;
  const latSpan = Math.abs(bounds.getNorth() - bounds.getSouth());
  const lonSpan = Math.abs(bounds.getEast() - bounds.getWest());
  const midLat = (bounds.getNorth() + bounds.getSouth()) / 2;
  const cosLat = Math.max(0.2, Math.cos((midLat * Math.PI) / 180));
  const diagDeg = Math.hypot(latSpan, lonSpan * cosLat);
  const nm = Math.round((diagDeg * 60) / 1.8);
  return Math.max(25, Math.min(250, nm));
}

export function translateAISShipTypePL(code) {
  const n = Number(code);
  if (!Number.isFinite(n) || n <= 0) return 'Jednostka morska';
  if (n >= 80 && n <= 89) return 'Tankowiec';
  if (n >= 70 && n <= 79) return 'Statek towarowy (Cargo)';
  if (n >= 60 && n <= 69) return 'Statek pasażerski / Prom';
  if (n === 30) return 'Statek rybacki';
  if (n === 31 || n === 32 || n === 52) return 'Holownik';
  if (n === 33) return 'Pogłębiarka';
  if (n === 35) return 'Jednostka wojskowa';
  if (n === 36) return 'Żaglowiec';
  if (n === 37) return 'Jacht / Rekreacyjny';
  if (n === 50) return 'Pilotówka';
  if (n === 51) return 'Jednostka ratownicza (SAR)';
  if (n === 55) return 'Jednostka służb / straż przybrzeżna';
  if (n >= 40 && n <= 49) return 'Jednostka szybkobieżna (HSC)';
  return 'Jednostka morska';
}

export function translateAISNavStatusPL(code) {
  if (code === undefined || code === null || code === '') return '';
  const n = Number(code);
  if (!Number.isFinite(n)) return String(code);
  switch (n) {
    case 0: return 'W drodze (napęd silnikowy)';
    case 1: return 'Na kotwicy';
    case 2: return 'Nie odpowiada za swoje ruchy';
    case 3: return 'Ograniczona zdolność manewrowa';
    case 4: return 'Ograniczona zanurzeniem';
    case 5: return 'Zacumowany w porcie';
    case 6: return 'Na mieliźnie';
    case 7: return 'Zajęty połowem';
    case 8: return 'Pod żaglami';
    default: return '';
  }
}

export function formatAgePL(ageSeconds) {
  const s = Number(ageSeconds);
  if (!Number.isFinite(s) || s < 0) return '';
  if (s < 60) return `${Math.round(s)} s temu`;
  if (s < 3600) return `${Math.round(s / 60)} min temu`;
  const hours = Math.floor(s / 3600);
  const mins = Math.round((s % 3600) / 60);
  return mins > 0 ? `${hours} godz. ${mins} min temu` : `${hours} godz. temu`;
}

function segmentBearingDeg(lon1, lat1, lon2, lat2) {
  const phi1 = (lat1 * Math.PI) / 180;
  const phi2 = (lat2 * Math.PI) / 180;
  const dLon = ((lon2 - lon1) * Math.PI) / 180;
  const y = Math.sin(dLon) * Math.cos(phi2);
  const x = Math.cos(phi1) * Math.sin(phi2) - Math.sin(phi1) * Math.cos(phi2) * Math.cos(dLon);
  return ((Math.atan2(y, x) * 180) / Math.PI + 360) % 360;
}

/**
 * Smoothly advances schedule-interpolated ("virtual") GeoJSON vehicles along
 * their upcoming road waypoints (`seg_path`) between server refreshes, and
 * strips `seg_path` from rendered MapLibre properties.
 */
export function advanceScheduledFeatures(features, elapsedSec = 0) {
  if (!Array.isArray(features) || features.length === 0) return [];
  const elapsed = Math.max(0, Math.min(20, Number(elapsedSec) || 0));

  return features.map((f) => {
    const props = f?.properties || {};
    const segPath = props.seg_path;
    const segRemSec = Number(props.seg_rem_sec) || 0;
    const dwellRemSec = Math.max(0, Number(props.dwell_rem_sec) || 0);

    const cleanProps = { ...props };
    delete cleanProps.seg_path;

    if (!Array.isArray(segPath) || segPath.length < 2 || segRemSec <= 0) {
      return { ...f, properties: cleanProps };
    }

    const moveSec = elapsed - dwellRemSec;
    if (moveSec <= 0) {
      return { ...f, properties: cleanProps };
    }

    const frac = Math.min(1, moveSec / segRemSec);
    const refLat = Number(segPath[0]?.[1]) || 52;
    const cosLat = Math.max(0.2, Math.cos((refLat * Math.PI) / 180));

    const cumDist = [0];
    for (let i = 0; i < segPath.length - 1; i++) {
      const a = segPath[i];
      const b = segPath[i + 1];
      const dLon = (b[0] - a[0]) * cosLat;
      const dLat = b[1] - a[1];
      cumDist.push(cumDist[i] + Math.hypot(dLon, dLat));
    }

    const totalLen = cumDist[cumDist.length - 1];
    if (totalLen <= 1e-8) {
      return { ...f, properties: cleanProps };
    }

    const target = frac * totalLen;
    let idx = 0;
    while (idx < cumDist.length - 2 && cumDist[idx + 1] < target) {
      idx++;
    }
    const segLen = cumDist[idx + 1] - cumDist[idx];
    const subFrac = segLen > 1e-9 ? Math.max(0, Math.min(1, (target - cumDist[idx]) / segLen)) : 0;
    const p1 = segPath[idx];
    const p2 = segPath[idx + 1];
    const lon = Math.round((p1[0] + (p2[0] - p1[0]) * subFrac) * 1e5) / 1e5;
    const lat = Math.round((p1[1] + (p2[1] - p1[1]) * subFrac) * 1e5) / 1e5;

    if (Math.hypot(p2[0] - p1[0], p2[1] - p1[1]) > 1e-6) {
      cleanProps.heading = Math.round(segmentBearingDeg(p1[0], p1[1], p2[0], p2[1]));
    }

    return {
      ...f,
      geometry: {
        ...f.geometry,
        coordinates: [lon, lat]
      },
      properties: cleanProps
    };
  });
}
