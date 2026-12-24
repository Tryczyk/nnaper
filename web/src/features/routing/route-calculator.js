import maplibregl from 'maplibre-gl';
import { apiJson } from '../../core/api.js';
import { getOsrmUrl } from '../../core/config.js';
import { getActiveProfileId } from '../auth/session.js';
import { inlineRoutePlaceLabel } from './route-geometry.js';
import { clearRouteAlternativesCards, renderRouteAlternativesCards } from './route-alternatives-ui.jsx';

function createScopedSignal(parentSignal, timeoutMs) {
  const controller = new AbortController();
  let timedOut = false;
  const onParentAbort = () => controller.abort();
  if (parentSignal) {
    if (parentSignal.aborted) {
      controller.abort();
    } else {
      parentSignal.addEventListener('abort', onParentAbort, { once: true });
    }
  }
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeoutMs);
  return {
    signal: controller.signal,
    didTimeout: () => timedOut,
    cleanup: () => {
      clearTimeout(timer);
      if (parentSignal) parentSignal.removeEventListener('abort', onParentAbort);
    }
  };
}

function appendWarningBanner(routePlannerStats, messages, critical = false) {
  if (!routePlannerStats || !Array.isArray(messages) || messages.length === 0) return;
  const banner = document.createElement('div');
  banner.className = critical ? 'route-warning-banner route-warning-banner--critical' : 'route-warning-banner';
  banner.setAttribute('role', 'alert');
  banner.textContent = messages.join(' ');
  routePlannerStats.appendChild(banner);
}

export function hasUserSelectedObstacles(prefs = {}, avoidPoints = []) {
  if (Array.isArray(avoidPoints) && avoidPoints.length > 0) return true;
  if (!prefs || typeof prefs !== 'object') return false;
  return Boolean(
    prefs.avoid_highways ||
    prefs.avoid_below_speed ||
    prefs.avoid_above_speed ||
    Number(prefs.aversion_highways) > 0 ||
    Number(prefs.aversion_below_speed) > 0 ||
    Number(prefs.aversion_above_speed) > 0 ||
    Number(prefs.aversion_speed_bumps) > 0 ||
    Number(prefs.aversion_intersections) > 0 ||
    Number(prefs.aversion_crossings) > 0 ||
    Number(prefs.aversion_traffic_signals) > 0 ||
    Number(prefs.aversion_roundabouts) > 0
  );
}

export function filterAlternativesForSelectedObstacles(alternatives, prefs = {}, avoidPoints = []) {
  const list = Array.isArray(alternatives) ? alternatives : [];
  if (hasUserSelectedObstacles(prefs, avoidPoints)) return list;
  return list.filter((alt) => alt && alt.id !== 'calm' && alt.label !== 'Bez przeszkód');
}

function hasActiveCustomPreferences(prefs = {}) {
  return Boolean(
    hasUserSelectedObstacles(prefs, []) ||
    prefs.avoid_traversed ||
    Number(prefs.aversion_traversed) > 0
  );
}

export async function requestOsrmRoutesForCoords(coordinates, { signal } = {}) {
  const resp = await fetch(
    `${getOsrmUrl()}/route/v1/driving/${coordinates}?overview=full&steps=false&geometries=geojson&alternatives=false`,
    { signal }
  );
  let data = null;
  try {
    data = await resp.json();
  } catch {
    data = null;
  }
  if (!resp.ok || (data?.code && data.code !== 'Ok')) {
    const code = data?.code || '';
    const err = new Error(
      code === 'NoRoute' || code === 'NoSegment'
        ? 'Brak połączenia drogowego między wybranymi punktami.'
        : `OSRM zwrócił błąd (${code || resp.status}).`
    );
    err.osrmCode = code;
    throw err;
  }
  return Array.isArray(data?.routes)
    ? data.routes.filter((r) => Array.isArray(r.geometry?.coordinates) && r.geometry.coordinates.length >= 2)
    : [];
}

function snapDraggedRoutePointsToLegs(routePoints, legs, layerRenderer, allPoints) {
  if (!Array.isArray(routePoints) || !Array.isArray(legs) || legs.length === 0) return;
  let snappedAny = false;
  routePoints.forEach((pt, idx) => {
    if (!pt?._needsRoadSnap || !pt.place) return;
    let snappedCoord = null;
    if (idx === 0) {
      const c0 = legs[0]?.coordinates || legs[0]?.geometry?.coordinates;
      if (Array.isArray(c0) && c0.length > 0) snappedCoord = c0[0];
    } else {
      const leg = legs[Math.min(idx - 1, legs.length - 1)];
      const coords = leg?.coordinates || leg?.geometry?.coordinates;
      if (Array.isArray(coords) && coords.length > 0) snappedCoord = coords[coords.length - 1];
    }
    if (Array.isArray(snappedCoord) && Number.isFinite(snappedCoord[0]) && Number.isFinite(snappedCoord[1])) {
      pt.place.lon = Number(snappedCoord[0]);
      pt.place.lat = Number(snappedCoord[1]);
      snappedAny = true;
    }
    pt._needsRoadSnap = false;
  });
  if (snappedAny && layerRenderer?.renderMapMarkersOnly) {
    layerRenderer.renderMapMarkersOnly(Array.isArray(allPoints) ? allPoints : routePoints);
  }
}

export async function executeRouteCalculation({
  map,
  calculationId,
  getCurrentCalcId,
  signal,
  forceAutoGenerate,
  getRoutePoints,
  getAllPoints,
  setPointsTrimmedToStart,
  autoRouteConfig,
  routeAvoidPoints,
  routePreferences,
  layerRenderer,
  briefing,
  routePlannerStats,
  alternativesContainer,
  onSelectAlternative,
  onRouteResolved,
  onRouteCleared
}) {
  const routePoints = getRoutePoints();
  const points = routePoints.map((p) => p.place);
  const shouldAutoGenerate = forceAutoGenerate || (autoRouteConfig.enabled && points.length === 1);

  if (points.length < 2 && !(shouldAutoGenerate && points.length >= 1)) {
    layerRenderer.clearInlineRouteLayer();
    if (routePlannerStats) routePlannerStats.textContent = points.length === 1 ? 'Wybierz co najmniej dwa punkty trasy lub użyj generatora trasy.' : '';
    return;
  }
  if (points.some((p) => !Number.isFinite(Number(p.lon)) || !Number.isFinite(Number(p.lat)))) {
    if (routePlannerStats) routePlannerStats.textContent = 'Jeden z punktów ma nieprawidłowe współrzędne.';
    return;
  }
  if (routePlannerStats) routePlannerStats.textContent = 'Wyznaczanie trasy...';
  clearRouteAlternativesCards(alternativesContainer);
  layerRenderer.clearInlineRouteLayer();

  const planScope = createScopedSignal(signal, 15000);
  try {
    const planData = await apiJson('/api/route/plan', {
      method: 'POST',
      signal: planScope.signal,
      json: {
        points: points.map((p) => [Number(p.lon), Number(p.lat)]),
        avoid_points: routeAvoidPoints,
        avoid_mode: 'exclude',
        preferences: routePreferences,
        auto_generate: shouldAutoGenerate,
        target_km: autoRouteConfig.target_km,
        target_minutes: autoRouteConfig.target_minutes,
        return_to_start: autoRouteConfig.return_to_start,
        prefer_new_roads: Boolean(shouldAutoGenerate && autoRouteConfig.prefer_new_roads),
        profile_id: getActiveProfileId(),
        alternatives: !shouldAutoGenerate
      },
      skipAuthEvent: true
    });
    if (signal?.aborted || calculationId !== getCurrentCalcId()) return;
    if (Array.isArray(planData.coordinates) && planData.coordinates.length >= 2) {
      if (shouldAutoGenerate) {
        setPointsTrimmedToStart();
        layerRenderer.clearInlineRouteMarkers();
      }
      const legs = (shouldAutoGenerate || !Array.isArray(planData.legs) || !planData.legs.length)
        ? [{ distance_m: planData.distance_m, duration_s: planData.duration_s, coordinates: planData.coordinates }]
        : planData.legs;
      if (!shouldAutoGenerate) {
        snapDraggedRoutePointsToLegs(routePoints, legs, layerRenderer, getAllPoints?.());
      }
      const segmentRoutes = layerRenderer.renderCalculatedLegs(legs, shouldAutoGenerate, routePoints);
      if (shouldAutoGenerate) {
        try {
          const bounds = new maplibregl.LngLatBounds(planData.coordinates[0], planData.coordinates[0]);
          planData.coordinates.forEach((c) => bounds.extend(c));
          map.fitBounds(bounds, { padding: 70, maxZoom: 15, duration: 750 });
        } catch {}
      }
      const obs = planData.obstacles || {};
      const statsParts = [
        `Przejścia: ${obs.crossings || 0}`, `Progi: ${obs.speed_bumps || 0}`,
        `Światła: ${obs.traffic_signals || 0}`, `Ronda: ${obs.roundabouts || 0}`,
        `Nowe drogi: ${planData.new_roads_m > 0 ? `${(planData.new_roads_m / 1000).toFixed(1)} km, ` : ''}${obs.new_roads_percent !== undefined ? obs.new_roads_percent : 100}%`
      ];
      if (planData.source === 'global_osrm') statsParts.push('(Global OSRM)');
      else if (planData.source === 'local_osrm') statsParts.push('(OSRM)');
      else if (planData.source === 'straight_line') statsParts.push('(Linia prosta)');
      briefing.renderRouteStatsWithFuel(planData.distance_m, planData.duration_s, statsParts.join(' | '), planData.coordinates, calculationId);

      const warnings = Array.isArray(planData.warnings) ? [...planData.warnings] : [];
      const isStraightLine = planData.source === 'straight_line';
      if (isStraightLine && warnings.length === 0) {
        warnings.push('Ostrzeżenie: brak połączenia drogowego lub niedostępny silnik trasowania — wyświetlono awaryjną linię prostą.');
      }
      appendWarningBanner(routePlannerStats, warnings, isStraightLine);

      const alts = filterAlternativesForSelectedObstacles(planData.alternatives, routePreferences, routeAvoidPoints);
      const activeAltId = alts[0]?.id || '';
      if (alts.length >= 2) {
        layerRenderer.renderAlternativePolylines(alts, activeAltId, onSelectAlternative);
        renderRouteAlternativesCards({
          container: alternativesContainer,
          alternatives: alts,
          activeId: activeAltId,
          onSelect: onSelectAlternative
        });
      }

      onRouteResolved({
        points: getRoutePoints().map((p) => ({ ...p.place, name: inlineRoutePlaceLabel(p.place) })),
        segmentRoutes,
        coordinates: planData.coordinates,
        steps: Array.isArray(planData.steps) ? planData.steps : [],
        cameras: [],
        distance: planData.distance_m,
        duration: planData.duration_s,
        isAuto: Boolean(shouldAutoGenerate),
        alternatives: alts,
        activeAlternativeId: activeAltId
      });
      return;
    }
  } catch (err) {
    if (signal?.aborted || calculationId !== getCurrentCalcId()) return;
    if (planScope.didTimeout()) {
      console.warn('Przekroczono limit czasu /api/route/plan (15 s) — próba fallbacku OSRM.');
    } else {
      console.warn('Fallback z /api/route/plan do OSRM:', err);
    }
  } finally {
    planScope.cleanup();
  }

  if (shouldAutoGenerate && points.length < 2) {
    onRouteCleared();
    layerRenderer.clearInlineRouteLayer();
    if (routePlannerStats) routePlannerStats.textContent = 'Nie udało się wygenerować trasy automatycznej (API niedostępne lub brak dróg w pobliżu).';
    return;
  }

  const osrmScope = createScopedSignal(signal, 8000);
  try {
    const osrmLegs = [];
    for (let i = 0; i < points.length - 1; i++) {
      const routes = await requestOsrmRoutesForCoords(
        `${points[i].lon},${points[i].lat};${points[i + 1].lon},${points[i + 1].lat}`,
        { signal: osrmScope.signal }
      );
      if (signal?.aborted || calculationId !== getCurrentCalcId()) return;
      if (!routes.length) throw new Error(`Brak trasy dla odcinka ${i + 1}`);
      osrmLegs.push(routes[0]);
    }
    snapDraggedRoutePointsToLegs(routePoints, osrmLegs, layerRenderer, getAllPoints?.());
    const segmentRoutes = layerRenderer.renderCalculatedLegs(osrmLegs, false, routePoints);
    const distance = segmentRoutes.reduce((sum, s) => sum + Number(s.distance || 0), 0);
    const duration = segmentRoutes.reduce((sum, s) => sum + Number(s.duration || 0), 0);
    const allCoords = segmentRoutes.flatMap((s) => (Array.isArray(s.geometry?.coordinates) ? s.geometry.coordinates : []));
    briefing.renderRouteStatsWithFuel(distance, duration, '(Bezpośredni fallback OSRM)', allCoords, calculationId);
    if ((routeAvoidPoints && routeAvoidPoints.length > 0) || hasActiveCustomPreferences(routePreferences)) {
      appendWarningBanner(
        routePlannerStats,
        ['Trasa wyznaczona bezpośrednio przez OSRM — strefy unikania i preferencje dróg zostały pominięte.'],
        false
      );
    }
    onRouteResolved({
      points: routePoints.map((p) => ({ ...p.place, name: inlineRoutePlaceLabel(p.place) })),
      segmentRoutes,
      coordinates: allCoords,
      steps: [],
      cameras: [],
      distance,
      duration,
      isAuto: false
    });
  } catch (err) {
    if (signal?.aborted || calculationId !== getCurrentCalcId()) return;
    onRouteCleared();
    layerRenderer.clearInlineRouteLayer();
    if (routePlannerStats) {
      routePlannerStats.textContent = osrmScope.didTimeout()
        ? 'Przekroczono limit czasu wyznaczania trasy.'
        : (err?.osrmCode === 'NoRoute' || err?.osrmCode === 'NoSegment'
          ? err.message
          : 'Nie udało się wyznaczyć trasy.');
    }
    console.error('Błąd wyznaczania trasy OSRM:', err);
  } finally {
    osrmScope.cleanup();
  }
}
