import maplibregl from 'maplibre-gl';
import { apiJson } from '../../core/api.js';
import { getOsrmUrl } from '../../core/config.js';
import { getActiveProfileId } from '../auth/session.js';
import { inlineRoutePlaceLabel } from './route-geometry.js';
import { clearRouteAlternativesCards, renderRouteAlternativesCards } from './route-alternatives-ui.js';

export async function requestOsrmRoutesForCoords(coordinates) {
  const resp = await fetch(`${getOsrmUrl()}/route/v1/driving/${coordinates}?overview=full&steps=false&geometries=geojson&alternatives=false`);
  if (!resp.ok) throw new Error(`OSRM zwrócił ${resp.status}`);
  const data = await resp.json();
  return Array.isArray(data.routes)
    ? data.routes.filter((r) => Array.isArray(r.geometry?.coordinates) && r.geometry.coordinates.length >= 2)
    : [];
}

export async function executeRouteCalculation({
  map,
  calculationId,
  getCurrentCalcId,
  forceAutoGenerate,
  getRoutePoints,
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

  try {
    const planData = await apiJson('/api/route/plan', {
      method: 'POST',
      json: {
        points: points.map((p) => [Number(p.lon), Number(p.lat)]),
        avoid_points: routeAvoidPoints,
        avoid_mode: 'exclude',
        preferences: routePreferences,
        auto_generate: shouldAutoGenerate,
        target_km: autoRouteConfig.target_km,
        target_minutes: autoRouteConfig.target_minutes,
        return_to_start: autoRouteConfig.return_to_start,
        profile_id: getActiveProfileId(),
        alternatives: !shouldAutoGenerate
      },
      skipAuthEvent: true
    });
    if (calculationId !== getCurrentCalcId()) return;
    if (Array.isArray(planData.coordinates) && planData.coordinates.length >= 2) {
      if (shouldAutoGenerate) {
        setPointsTrimmedToStart();
        layerRenderer.clearInlineRouteMarkers();
      }
      const legs = (shouldAutoGenerate || !Array.isArray(planData.legs) || !planData.legs.length)
        ? [{ distance_m: planData.distance_m, duration_s: planData.duration_s, coordinates: planData.coordinates }]
        : planData.legs;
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
        `Nowe drogi: ${obs.new_roads_percent !== undefined ? obs.new_roads_percent : 100}%`
      ];
      if (planData.source === 'global_osrm') statsParts.push('(Global OSRM)');
      briefing.renderRouteStatsWithFuel(planData.distance_m, planData.duration_s, statsParts.join(' | '), planData.coordinates, calculationId);

      const alts = Array.isArray(planData.alternatives) ? planData.alternatives : [];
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
    console.warn('Fallback z /api/route/plan do OSRM:', err);
  }

  try {
    const osrmLegs = [];
    for (let i = 0; i < points.length - 1; i++) {
      const routes = await requestOsrmRoutesForCoords(`${points[i].lon},${points[i].lat};${points[i + 1].lon},${points[i + 1].lat}`);
      if (calculationId !== getCurrentCalcId()) return;
      if (!routes.length) throw new Error(`Brak trasy dla odcinka ${i + 1}`);
      osrmLegs.push(routes[0]);
    }
    const segmentRoutes = layerRenderer.renderCalculatedLegs(osrmLegs, false, routePoints);
    const distance = segmentRoutes.reduce((sum, s) => sum + Number(s.distance || 0), 0);
    const duration = segmentRoutes.reduce((sum, s) => sum + Number(s.duration || 0), 0);
    const allCoords = segmentRoutes.flatMap((s) => (Array.isArray(s.geometry?.coordinates) ? s.geometry.coordinates : []));
    briefing.renderRouteStatsWithFuel(distance, duration, '', allCoords, calculationId);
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
    onRouteCleared();
    layerRenderer.clearInlineRouteLayer();
    if (routePlannerStats) routePlannerStats.textContent = 'Nie udało się wyznaczyć trasy.';
    console.error('Błąd wyznaczania trasy OSRM:', err);
  }
}
