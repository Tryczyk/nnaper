import { haversineMeters } from '../../core/geo.js';

const DEG_TO_RAD = Math.PI / 180;
const RAD_TO_DEG = 180 / Math.PI;
const EARTH_R = 6371000;

export function computeBearingDeg(lat1, lon1, lat2, lon2) {
  const phi1 = Number(lat1) * DEG_TO_RAD;
  const phi2 = Number(lat2) * DEG_TO_RAD;
  const dLam = (Number(lon2) - Number(lon1)) * DEG_TO_RAD;
  const y = Math.sin(dLam) * Math.cos(phi2);
  const x = Math.cos(phi1) * Math.sin(phi2) - Math.sin(phi1) * Math.cos(phi2) * Math.cos(dLam);
  if (x === 0 && y === 0) return 0;
  return ((Math.atan2(y, x) * RAD_TO_DEG) + 360) % 360;
}

export function normalizeAngleDiff(inBearing, outBearing) {
  let diff = ((Number(outBearing) - Number(inBearing) + 540) % 360) - 180;
  if (diff <= -180) diff += 360;
  return diff;
}

export function computeRouteCumDist(coords) {
  if (!Array.isArray(coords) || coords.length === 0) return [];
  const cum = new Array(coords.length);
  cum[0] = 0;
  for (let i = 1; i < coords.length; i++) {
    const p = coords[i - 1];
    const c = coords[i];
    const d = haversineMeters(Number(p[1]), Number(p[0]), Number(c[1]), Number(c[0]));
    cum[i] = cum[i - 1] + (Number.isFinite(d) ? d : 0);
  }
  return cum;
}

function projectOnSegmentRange(lat, lon, coords, cumDist, startIdx, endIdx) {
  const cosLat = Math.max(0.15, Math.cos(lat * DEG_TO_RAD));
  const mPerDegLat = DEG_TO_RAD * EARTH_R;
  const mPerDegLon = mPerDegLat * cosLat;

  let bestDistSq = Infinity;
  let best = null;

  for (let i = startIdx; i <= endIdx; i++) {
    const a = coords[i];
    const b = coords[i + 1];
    const ax = (Number(a[0]) - lon) * mPerDegLon;
    const ay = (Number(a[1]) - lat) * mPerDegLat;
    const bx = (Number(b[0]) - lon) * mPerDegLon;
    const by = (Number(b[1]) - lat) * mPerDegLat;

    const dx = bx - ax;
    const dy = by - ay;
    const lenSq = dx * dx + dy * dy;
    let t = lenSq > 1e-6 ? -(ax * dx + ay * dy) / lenSq : 0;
    t = Math.max(0, Math.min(1, t));

    const px = ax + t * dx;
    const py = ay + t * dy;
    const distSq = px * px + py * py;
    if (distSq < bestDistSq) {
      bestDistSq = distSq;
      const segLen = Math.max(0, (cumDist[i + 1] || 0) - (cumDist[i] || 0));
      const alongRouteM = (cumDist[i] || 0) + t * segLen;
      best = {
        distToRouteM: Math.sqrt(distSq),
        snappedLon: Number(a[0]) + t * (Number(b[0]) - Number(a[0])),
        snappedLat: Number(a[1]) + t * (Number(b[1]) - Number(a[1])),
        segmentIndex: i,
        t,
        alongRouteM,
        remainingM: Math.max(0, (cumDist[cumDist.length - 1] || 0) - alongRouteM),
        routeBearingDeg: computeBearingDeg(a[1], a[0], b[1], b[0])
      };
    }
  }
  return best;
}

export function projectPointOnPolyline(lat, lon, coords, cumDist, hintSegIdx = 0) {
  if (!Array.isArray(coords) || coords.length < 2) return null;
  const maxSeg = coords.length - 2;
  const safeHint = Math.max(0, Math.min(maxSeg, Number(hintSegIdx) || 0));
  const winStart = Math.max(0, safeHint - 10);
  const winEnd = Math.min(maxSeg, safeHint + 60);

  let best = projectOnSegmentRange(lat, lon, coords, cumDist, winStart, winEnd);
  if ((!best || best.distToRouteM > 60) && (winStart > 0 || winEnd < maxSeg)) {
    const full = projectOnSegmentRange(lat, lon, coords, cumDist, 0, maxSeg);
    if (full && (!best || full.distToRouteM < best.distToRouteM)) {
      best = full;
    }
  }
  return best;
}

function classifyFallbackTurn(angle) {
  const abs = Math.abs(angle);
  if (abs >= 160) return { maneuver: 'uturn', instruction: 'Zawróć' };
  if (angle > 0) {
    if (angle < 55) return { maneuver: 'slight_right', instruction: 'Trzymaj się prawej' };
    if (angle < 130) return { maneuver: 'right', instruction: 'Skręć w prawo' };
    return { maneuver: 'sharp_right', instruction: 'Skręć ostro w prawo' };
  }
  if (angle > -55) return { maneuver: 'slight_left', instruction: 'Trzymaj się lewej' };
  if (angle > -130) return { maneuver: 'left', instruction: 'Skręć w lewo' };
  return { maneuver: 'sharp_left', instruction: 'Skręć ostro w lewo' };
}

export function synthesizeFallbackStepsFromCoords(coords, totalDistM = 0, totalDurS = 0) {
  if (!Array.isArray(coords) || coords.length < 2) return [];
  const cum = computeRouteCumDist(coords);
  const polyDist = cum[cum.length - 1] || Math.max(1, totalDistM);
  const durTotal = totalDurS > 0 ? totalDurS : polyDist / 12.5;

  const points = [{ idx: 0, maneuver: 'depart', instruction: 'Ruszaj' }];
  let lastTurnAlong = 0;

  for (let i = 1; i < coords.length - 1; i++) {
    if (cum[i] - lastTurnAlong < 25) continue;
    let prevIdx = i - 1;
    while (prevIdx > 0 && cum[i] - cum[prevIdx] < 20) prevIdx--;
    let nextIdx = i + 1;
    while (nextIdx < coords.length - 1 && cum[nextIdx] - cum[i] < 20) nextIdx++;

    const inB = computeBearingDeg(coords[prevIdx][1], coords[prevIdx][0], coords[i][1], coords[i][0]);
    const outB = computeBearingDeg(coords[i][1], coords[i][0], coords[nextIdx][1], coords[nextIdx][0]);
    const angle = normalizeAngleDiff(inB, outB);
    if (Math.abs(angle) >= 32) {
      const turn = classifyFallbackTurn(angle);
      points.push({ idx: i, ...turn });
      lastTurnAlong = cum[i];
    }
  }

  points.push({ idx: coords.length - 1, maneuver: 'arrive', instruction: 'Dojechałeś do celu' });

  return points.map((pt, idx) => {
    const nextAlong = idx < points.length - 1 ? cum[points[idx + 1].idx] : cum[pt.idx];
    const distM = Math.max(0, nextAlong - cum[pt.idx]);
    return {
      maneuver: pt.maneuver,
      instruction: pt.instruction,
      road_name: '',
      distance_m: Math.round(distM * 10) / 10,
      duration_s: Math.round(((distM / polyDist) * durTotal) * 10) / 10,
      location: coords[pt.idx],
      coord_index: pt.idx
    };
  });
}

export function normalizeRouteSteps(rawSteps, coords, cumDist, totalDistM = 0, totalDurS = 0) {
  const source = Array.isArray(rawSteps) && rawSteps.length >= 2
    ? rawSteps
    : synthesizeFallbackStepsFromCoords(coords, totalDistM, totalDurS);

  const maxIdx = Math.max(0, coords.length - 1);
  let lastAlong = 0;
  return source.map((st, i) => {
    const idx = Math.max(0, Math.min(maxIdx, Number(st.coord_index) || 0));
    let alongM = Number(cumDist[idx]) || 0;
    if (i === source.length - 1 && st.maneuver === 'arrive') {
      alongM = Number(cumDist[maxIdx]) || alongM;
    }
    if (alongM < lastAlong) alongM = lastAlong;
    lastAlong = alongM;
    return {
      ...st,
      coord_index: idx,
      alongM
    };
  });
}

/** Fotoradary z poprzedniej trasy, które leżą też na nowej, z kilometrażem liczonym od jej początku. */
export function carryCamerasToRoute(cameras, coords, cumDist) {
  return (cameras || []).flatMap((cam) => {
    const lat = Number(cam.lat);
    const lon = Number(cam.lon);
    if (!Number.isFinite(lat) || !Number.isFinite(lon)) return [];
    const proj = projectPointOnPolyline(lat, lon, coords, cumDist);
    return proj && proj.distToRouteM <= 25 ? [{ ...cam, km_from_start: proj.alongRouteM / 1000 }] : [];
  });
}

function findUpcomingCamera(cameras, lat, lon, alongRouteM) {
  if (!Array.isArray(cameras) || cameras.length === 0) return null;
  let best = null;
  for (const cam of cameras) {
    let distM = NaN;
    if (Number.isFinite(Number(cam.km_from_start))) {
      const delta = Number(cam.km_from_start) * 1000 - alongRouteM;
      if (delta >= -20 && delta <= 600) distM = Math.max(0, delta);
    } else if (Number.isFinite(Number(cam.lat)) && Number.isFinite(Number(cam.lon))) {
      const d = haversineMeters(lat, lon, Number(cam.lat), Number(cam.lon));
      if (d <= 600) distM = d;
    }
    if (Number.isFinite(distM) && (!best || distM < best.distanceM)) {
      best = {
        label: cam.label || cam.name || 'Fotoradar',
        distanceM: Math.round(distM),
        maxspeed: cam.maxspeed || '',
        road_ref: cam.road_ref || ''
      };
    }
  }
  return best;
}

export function resolveNavigationState(fix, navRoute, prevProgress = null) {
  if (!fix || !navRoute?.coords?.length || navRoute.coords.length < 2) return null;
  const lat = Number(fix.lat);
  const lon = Number(fix.lon);
  if (!Number.isFinite(lat) || !Number.isFinite(lon)) return null;

  const nowMs = Number.isFinite(fix.timestampMs) ? fix.timestampMs : Date.now();
  const proj = projectPointOnPolyline(lat, lon, navRoute.coords, navRoute.cumDist, prevProgress?.segmentIndex || 0);
  if (!proj) return null;

  const polyLen = Math.max(1, navRoute.cumDist[navRoute.cumDist.length - 1] || navRoute.distanceM || 1);
  const remainingRatio = Math.max(0, Math.min(1, proj.remainingM / polyLen));
  const totalDistM = navRoute.distanceM > 0 ? navRoute.distanceM : polyLen;
  const totalDurS = navRoute.durationS > 0 ? navRoute.durationS : polyLen / 12.5;
  const remainingM = Math.round(totalDistM * remainingRatio);
  const remainingS = Math.max(0, Math.round(totalDurS * remainingRatio));
  const etaTimestampMs = nowMs + remainingS * 1000;

  let speedKmh = 0;
  if (Number.isFinite(fix.speedMs) && fix.speedMs >= 0) {
    speedKmh = fix.speedMs * 3.6;
  } else if (prevProgress && nowMs > prevProgress.timestampMs) {
    const dt = (nowMs - prevProgress.timestampMs) / 1000;
    if (dt > 0 && dt <= 30) {
      const moved = haversineMeters(prevProgress.lat, prevProgress.lon, lat, lon);
      speedKmh = (moved / dt) * 3.6;
    }
  }
  speedKmh = Math.max(0, Math.min(300, Math.round(speedKmh)));

  const hasValidHeading = Number.isFinite(fix.headingDeg) && fix.headingDeg >= 0 && fix.headingDeg <= 360;
  const displayHeading = speedKmh >= 5 && hasValidHeading ? fix.headingDeg : proj.routeBearingDeg;

  const steps = navRoute.steps || [];
  let nextStepIndex = steps.findIndex((st, idx) => idx > 0 && st.alongM > proj.alongRouteM + 12);
  if (nextStepIndex === -1) nextStepIndex = Math.max(0, steps.length - 1);

  const nextStep = steps[nextStepIndex] || { maneuver: 'arrive', instruction: 'Dojechałeś do celu', alongM: polyLen, road_name: '' };
  const currentStep = steps[Math.max(0, nextStepIndex - 1)] || nextStep;
  const upcomingStep = nextStepIndex + 1 < steps.length ? steps[nextStepIndex + 1] : null;
  const distToManeuverM = Math.max(0, Math.round(nextStep.alongM - proj.alongRouteM));
  const arrived = remainingM <= 25 || (nextStep.maneuver === 'arrive' && distToManeuverM <= 25);
  const offRoute = proj.distToRouteM > 45;

  return {
    ...proj,
    lat,
    lon,
    timestampMs: nowMs,
    speedKmh,
    displayHeading,
    totalDistM,
    remainingM,
    remainingS,
    etaTimestampMs,
    progressRatio: 1 - remainingRatio,
    nextStepIndex,
    nextStep,
    upcomingStep,
    currentRoadName: currentStep.road_name || '',
    speedLimitKmh: Number(currentStep.speed_limit_kmh) || 0,
    distToManeuverM,
    arrived,
    offRoute,
    upcomingCamera: findUpcomingCamera(navRoute.cameras, lat, lon, proj.alongRouteM)
  };
}

export function formatNavDistance(meters) {
  const m = Math.max(0, Number(meters) || 0);
  if (m < 50) return `${Math.max(0, Math.round(m / 5) * 5)} m`;
  if (m < 1000) return `${Math.round(m / 10) * 10} m`;
  const km = m / 1000;
  return km < 10 ? `${(Math.round(m / 100) / 10).toFixed(1).replace('.', ',')} km` : `${Math.round(km)} km`;
}

export function formatNavDuration(seconds) {
  const totalMin = Math.max(0, Math.round((Number(seconds) || 0) / 60));
  if (totalMin < 60) return `${totalMin} min`;
  const h = Math.floor(totalMin / 60);
  const m = totalMin % 60;
  return m > 0 ? `${h} h ${m} min` : `${h} h`;
}

export function formatEtaClock(etaMs) {
  const d = new Date(Number(etaMs) || Date.now());
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  return `${hh}:${mm}`;
}

export function buildUpcomingTurnList(steps, nextStepIndex = 0, alongRouteM = 0) {
  if (!Array.isArray(steps) || steps.length === 0) return [];
  const startIdx = Math.max(0, Math.min(steps.length - 1, Number(nextStepIndex) || 0));
  const curAlong = Math.max(0, Number(alongRouteM) || 0);
  const items = [];
  for (let i = startIdx; i < steps.length; i++) {
    const st = steps[i] || {};
    const stepAlong = Math.max(curAlong, Number(st.alongM) || 0);
    items.push({
      index: i,
      maneuver: st.maneuver || 'straight',
      instruction: st.instruction || 'Kontynuuj jazdę',
      roadName: st.road_name || '',
      distanceToStepM: Math.max(0, Math.round(stepAlong - curAlong)),
      legDistanceM: Math.max(0, Math.round(Number(st.distance_m) || 0))
    });
  }
  return items;
}

export function resolveNavTheme(pref = 'auto', hour = new Date().getHours()) {
  if (pref === 'day' || pref === 'night') return pref;
  const h = Number(hour);
  if (Number.isFinite(h) && h >= 6 && h <= 19) return 'day';
  return 'night';
}
