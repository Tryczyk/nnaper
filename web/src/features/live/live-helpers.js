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
