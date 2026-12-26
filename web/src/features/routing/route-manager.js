import { copyTextToClipboard, showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { readJSON, removeKey } from '../../core/storage.js';
import { buildGoogleMapsRouteUrl, parseGoogleMapsRouteUrl } from './google-maps-url.js';
import { createRouteAvoidControls } from './route-avoid-controls.js';
import { mountRoutePlannerWizard } from './RoutePlannerPanel.jsx';
import { createRouteBriefingRenderer } from './route-briefing.js';
import {
  executeRouteCalculation,
  filterAlternativesForSelectedObstacles
} from './route-calculator.js';
import { bindRouteContextAndExport } from './route-context-export.js';
import { createRouteGeocoder } from './route-geocoder.js';
import { assignPointColor, extractPlannedRouteExportData, normalizePointTypes } from './route-geometry.js';
import { createRouteMapLayerRenderer } from './route-map-layers.js';
import { clearRouteAlternativesCards, renderRouteAlternativesCards } from './route-alternatives-ui.jsx';
import { createRouteStopsUi } from './route-stops-ui.js';
import { mountOfflineRoutesUI } from './offline-routes-ui.jsx';
import { mountSavedItemsPlannerUI } from './saved-items-ui.jsx';

export function initRouteManager(map, { locateUserOnMap } = {}) {
  const routePlannerPanel = document.getElementById('route-planner-panel');
  if (routePlannerPanel) {
    mountRoutePlannerWizard(routePlannerPanel, { map, locateUserOnMap });
  }
  const routeStartSuggestions = document.getElementById('route-start-suggestions');
  const routePlannerStops = document.getElementById('route-planner-stops');
  const routePlannerStats = document.getElementById('route-planner-stats');
  const routePlannerHint = document.getElementById('route-planner-hint');
  const btnRouteStartNav = document.getElementById('btn-route-start-nav');
  const btnRouteSimNav = document.getElementById('btn-route-sim-nav');
  const btnRouteSaveOffline = document.getElementById('btn-route-save-offline');
  const routeOfflineSection = document.getElementById('route-offline-list-section');
  const btnRouteGoogleMaps = document.getElementById('btn-route-google-maps');
  const routeGoogleOutput = document.getElementById('route-google-output');
  const routeGoogleUrl = document.getElementById('route-google-url');
  const btnCopyGoogleUrl = document.getElementById('btn-copy-google-url');
  const btnOpenGoogleUrl = document.getElementById('btn-open-google-url');
  const routeGoogleFeedback = document.getElementById('route-google-feedback');
  const btnRouteImportClipboard = document.getElementById('btn-route-import-clipboard');
  const routeImportFeedback = document.getElementById('route-import-feedback');
  const inlineContextMenu = document.getElementById('inline-route-context-menu');
  const mapContextMenu = document.getElementById('map-context-menu');

  if (inlineContextMenu) document.body.appendChild(inlineContextMenu);
  if (mapContextMenu) document.body.appendChild(mapContextMenu);

  const colorSeqRef = { value: 0 };
  let inlineRouteState = { points: [], mode: null };
  let lastCalculatedPlannedRoute = null;
  let routeAvoidPoints = [];
  let inlineRouteCalculationTimer = null;
  let inlineRouteCalculationId = 0;
  let activeRouteAbortController = null;
  let importFeedbackTimer = null;

  const routePreferences = {
    aversion_traversed: 0, aversion_highways: 0, aversion_below_speed: 0,
    avoid_below_speed_kmh: 50, avoid_below_speed: false,
    aversion_above_speed: 0, avoid_above_speed_kmh: 90, avoid_above_speed: false,
    aversion_speed_bumps: 0, aversion_intersections: 0, aversion_crossings: 0,
    aversion_roundabouts: 0, aversion_traffic_signals: 0,
    avoid_traversed: false, avoid_highways: false
  };
  const routeAlternativesContainer = document.getElementById('route-alternatives-container');
  const autoRouteConfig = { enabled: false, target_km: 25, target_minutes: 35, return_to_start: true, prefer_new_roads: false };

  let avoidControls = null;

  const layerRenderer = createRouteMapLayerRenderer(map, {
    colorSeqRef,
    isPickingAvoidPoint: () => Boolean(avoidControls?.isPickingAvoidPoint?.()),
    onMarkerDragEnd: (point) => {
      stopsUi.renderInlineRouteLists();
      scheduleInlineRouteCalculation(80);
      geocoder.reverseGeocodeInlinePoint(point);
      updateGoogleMapsOutputIfVisible();
    },
    onViaMarkerRemove: (point) => {
      const idx = inlineRouteState.points.indexOf(point);
      if (idx === -1) return;
      inlineRouteState.points.splice(idx, 1);
      normalizePointTypes(inlineRouteState.points);
      renderInlineRouteMarkers();
      scheduleInlineRouteCalculation(60);
      updateGoogleMapsOutputIfVisible();
    },
    onPolylineDragInsert: (legIndex, lon, lat) => {
      // If user drags an auto-generated loop/route that only had a start point, materialize its end point first
      const validBefore = inlineRouteState.points.filter((p) => p?.place);
      if (validBefore.length < 2 && Array.isArray(lastCalculatedPlannedRoute?.coordinates) && lastCalculatedPlannedRoute.coordinates.length >= 2) {
        const coords = lastCalculatedPlannedRoute.coordinates;
        const firstC = coords[0];
        const lastC = coords[coords.length - 1];
        if (validBefore.length === 0) {
          const pStart = { type: 'start', place: { lon: firstC[0], lat: firstC[1], name: 'Start', display_name: `${firstC[1].toFixed(5)}, ${firstC[0].toFixed(5)}` } };
          assignPointColor(pStart, null, null, colorSeqRef);
          inlineRouteState.points.push(pStart);
        }
        const pEnd = { type: 'destination', place: { lon: lastC[0], lat: lastC[1], name: 'Cel', display_name: `${lastC[1].toFixed(5)}, ${lastC[0].toFixed(5)}` } };
        assignPointColor(pEnd, inlineRouteState.points[0], null, colorSeqRef);
        inlineRouteState.points.push(pEnd);
        autoRouteConfig.enabled = false;
      }

      const pts = inlineRouteState.points;
      let validSeen = -1;
      let insertAfterIdx = pts.length - 2;
      for (let i = 0; i < pts.length; i++) {
        if (pts[i]?.place) {
          validSeen++;
          if (validSeen === legIndex) {
            insertAfterIdx = i;
            break;
          }
        }
      }
      insertAfterIdx = Math.max(0, Math.min(insertAfterIdx, Math.max(0, pts.length - 1)));
      const place = {
        lon: Number(lon),
        lat: Number(lat),
        name: 'Punkt kształtujący',
        display_name: `${Number(lat).toFixed(5)}, ${Number(lon).toFixed(5)}`
      };
      const viaPoint = { type: 'stop', isVia: true, _needsRoadSnap: true, place };
      assignPointColor(viaPoint, pts[insertAfterIdx], pts[insertAfterIdx + 1], colorSeqRef);
      pts.splice(insertAfterIdx + 1, 0, viaPoint);
      normalizePointTypes(pts);
      renderInlineRouteMarkers();
      scheduleInlineRouteCalculation(60);
      geocoder.reverseGeocodeInlinePoint(viaPoint);
      updateGoogleMapsOutputIfVisible();
    }
  });
  const geocoder = createRouteGeocoder({ getPoints: () => inlineRouteState.points, routePlannerStops });
  const briefing = createRouteBriefingRenderer({
    map,
    routePlannerStats,
    getCalcId: () => inlineRouteCalculationId,
    onCamerasLoaded: (cameras, coordinates) => {
      if (lastCalculatedPlannedRoute?.coordinates !== coordinates) return;
      lastCalculatedPlannedRoute.cameras = cameras;
      events.emit(EVENTS.ROUTE_CAMERAS_LOADED, { coordinates, cameras });
    }
  });

  function syncNavButtonsState() {
    const ready = Boolean(lastCalculatedPlannedRoute?.coordinates?.length >= 2);
    if (btnRouteStartNav) btnRouteStartNav.disabled = !ready;
    if (btnRouteSimNav) btnRouteSimNav.disabled = !ready;
    if (btnRouteSaveOffline) btnRouteSaveOffline.disabled = !ready;
    avoidControls?.setAutoExportVisible?.(Boolean(ready && lastCalculatedPlannedRoute?.isAuto));
  }

  function buildActiveGoogleMapsUrl() {
    let sourcePlaces = inlineRouteState.points.map((p) => p?.place).filter(Boolean);
    if (sourcePlaces.length < 2 && Array.isArray(lastCalculatedPlannedRoute?.points)) {
      sourcePlaces = lastCalculatedPlannedRoute.points;
    }
    return buildGoogleMapsRouteUrl(sourcePlaces, {
      coordinates: lastCalculatedPlannedRoute?.coordinates,
      legs: lastCalculatedPlannedRoute?.segmentRoutes
    });
  }

  function updateGoogleMapsOutputIfVisible(forceVisibility) {
    if (!routeGoogleOutput) return;
    const url = buildActiveGoogleMapsUrl();
    if (typeof forceVisibility === 'boolean') {
      routeGoogleOutput.style.display = (forceVisibility && url) ? 'block' : 'none';
    } else if (routeGoogleOutput.style.display === 'none') {
      return;
    }
    if (routeGoogleUrl) routeGoogleUrl.value = url || '';
    if (btnOpenGoogleUrl) {
      if (url) btnOpenGoogleUrl.href = url;
      else btnOpenGoogleUrl.removeAttribute('href');
    }
  }

  const stopsUi = createRouteStopsUi({
    routePlannerStops,
    routePlannerHint,
    geocoder,
    colorSeqRef,
    getPoints: () => inlineRouteState.points,
    onPointsChanged: (markersOnly) => {
      layerRenderer.renderMapMarkersOnly(inlineRouteState.points);
      if (!markersOnly) stopsUi.renderInlineRouteLists();
    },
    onScheduleRecalc: () => scheduleInlineRouteCalculation(),
    onSyncGoogleOutput: updateGoogleMapsOutputIfVisible
  });

  const renderInlineRouteMarkers = () => {
    layerRenderer.renderMapMarkersOnly(inlineRouteState.points);
    stopsUi.renderInlineRouteLists();
  };

  function setStartPointFromCoords(lon, lat, label) {
    const place = { lon: Number(lon), lat: Number(lat), name: label, display_name: label };
    let targetPoint;
    if (!inlineRouteState.points.length) {
      targetPoint = { type: 'start', place };
      assignPointColor(targetPoint, null, null, colorSeqRef);
      inlineRouteState.points.push(targetPoint);
    } else {
      inlineRouteState.points[0].place = place;
      targetPoint = inlineRouteState.points[0];
    }
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();
    geocoder.reverseGeocodeInlinePoint(targetPoint);
  }

  function selectAlternativeRoute(alt) {
    if (!alt || !Array.isArray(alt.coordinates) || alt.coordinates.length < 2) return;
    const legs = Array.isArray(alt.legs) && alt.legs.length
      ? alt.legs
      : [{ distance_m: alt.distance_m, duration_s: alt.duration_s, coordinates: alt.coordinates }];
    const segmentRoutes = layerRenderer.renderCalculatedLegs(legs, false, inlineRouteState.points.filter((p) => p?.place));
    const alts = filterAlternativesForSelectedObstacles(
      lastCalculatedPlannedRoute?.alternatives || [],
      routePreferences,
      routeAvoidPoints
    );
    layerRenderer.renderAlternativePolylines(alts, alt.id, selectAlternativeRoute);
    renderRouteAlternativesCards({
      container: routeAlternativesContainer,
      alternatives: alts,
      activeId: alt.id,
      onSelect: selectAlternativeRoute
    });
    const obs = alt.obstacles || {};
    const statsParts = [
      `Przejścia: ${obs.crossings || 0}`, `Progi: ${obs.speed_bumps || 0}`,
      `Światła: ${obs.traffic_signals || 0}`, `Ronda: ${obs.roundabouts || 0}`,
      `Nowe drogi: ${obs.new_roads_percent !== undefined ? obs.new_roads_percent : 100}%`
    ];
    briefing.renderRouteStatsWithFuel(alt.distance_m, alt.duration_s, statsParts.join(' | '), alt.coordinates, inlineRouteCalculationId);
    lastCalculatedPlannedRoute = {
      ...(lastCalculatedPlannedRoute || {}),
      segmentRoutes,
      coordinates: alt.coordinates,
      steps: Array.isArray(alt.steps) ? alt.steps : [],
      cameras: [],
      distance: alt.distance_m,
      duration: alt.duration_s,
      activeAlternativeId: alt.id
    };
    syncNavButtonsState();
    updateGoogleMapsOutputIfVisible();
  }

  function abortActiveRouteCalculation() {
    if (activeRouteAbortController) {
      try { activeRouteAbortController.abort(); } catch {}
      activeRouteAbortController = null;
    }
  }

  function calculateInlineRoute(forceAutoGenerate = false) {
    abortActiveRouteCalculation();
    const calculationId = ++inlineRouteCalculationId;
    activeRouteAbortController = new AbortController();
    return executeRouteCalculation({
      map,
      calculationId,
      getCurrentCalcId: () => inlineRouteCalculationId,
      signal: activeRouteAbortController.signal,
      forceAutoGenerate,
      getRoutePoints: () => inlineRouteState.points.filter((p) => p?.place),
      getAllPoints: () => inlineRouteState.points,
      setPointsTrimmedToStart: () => {
        if (inlineRouteState.points.length > 1) inlineRouteState.points = [inlineRouteState.points[0]];
      },
      autoRouteConfig,
      routeAvoidPoints,
      routePreferences,
      layerRenderer,
      briefing,
      routePlannerStats,
      alternativesContainer: routeAlternativesContainer,
      onSelectAlternative: selectAlternativeRoute,
      onRouteResolved: (resolved) => {
        lastCalculatedPlannedRoute = resolved;
        syncNavButtonsState();
        updateGoogleMapsOutputIfVisible(true);
      },
      onRouteCleared: () => {
        lastCalculatedPlannedRoute = null;
        syncNavButtonsState();
        updateGoogleMapsOutputIfVisible(false);
      }
    });
  }

  function scheduleInlineRouteCalculation(delayMs = 350) {
    clearTimeout(inlineRouteCalculationTimer);
    abortActiveRouteCalculation();
    inlineRouteCalculationId++;
    lastCalculatedPlannedRoute = null;
    syncNavButtonsState();
    layerRenderer.clearInlineRouteLayer();
    const validCount = inlineRouteState.points.filter((p) => p?.place).length;
    if (routePlannerStats) {
      if (validCount === 0) routePlannerStats.textContent = '';
      else if (validCount < 2 && !autoRouteConfig.enabled) routePlannerStats.textContent = 'Wybierz co najmniej dwa punkty trasy (lub użyj generatora trasy).';
      else routePlannerStats.textContent = 'Wyznaczanie trasy...';
    }
    inlineRouteCalculationTimer = setTimeout(() => calculateInlineRoute(false), delayMs);
  }

  avoidControls = createRouteAvoidControls({
    map,
    routePlannerPanel,
    routePlannerStats,
    routePlannerHint,
    locateUserOnMap,
    routePreferences,
    autoRouteConfig,
    getAvoidPoints: () => routeAvoidPoints,
    setAvoidPoints: (next) => { routeAvoidPoints = next; },
    renderAvoidZones: () => layerRenderer.renderAvoidZonesOnMap(routeAvoidPoints, () => {
      avoidControls.renderAvoidPointsUI();
      scheduleInlineRouteCalculation();
    }),
    scheduleCalculation: scheduleInlineRouteCalculation,
    setStartFromCoords: setStartPointFromCoords,
    onGenerateAutoRoute: async () => {
      const validPts = inlineRouteState.points.filter((p) => p?.place);
      if (validPts.length === 0) {
        const c = map.getCenter();
        setStartPointFromCoords(c.lng, c.lat, `${c.lat.toFixed(4)}, ${c.lng.toFixed(4)}`);
      } else if (autoRouteConfig.return_to_start || validPts.length < 2 || validPts.length === 10) {
        inlineRouteState.points = [validPts[0]];
      } else {
        inlineRouteState.points = [validPts[0], validPts[validPts.length - 1]];
      }
      await calculateInlineRoute(true);
    },
    onOpenAutoGoogleMaps: () => {
      const url = buildActiveGoogleMapsUrl();
      if (!url) {
        if (routePlannerStats) routePlannerStats.textContent = 'Najpierw wygeneruj trasę rekreacyjną.';
        return;
      }
      updateGoogleMapsOutputIfVisible(true);
      window.open(url, '_blank', 'noopener,noreferrer');
    },
    onCopyAutoGoogleMaps: () => {
      const url = buildActiveGoogleMapsUrl();
      if (!url) {
        if (routePlannerStats) routePlannerStats.textContent = 'Najpierw wygeneruj trasę rekreacyjną.';
        return;
      }
      updateGoogleMapsOutputIfVisible(true);
      copyTextToClipboard(url)
        .then(() => showToast('Skopiowano link Google Maps trasy rekreacyjnej'))
        .catch(() => {});
    }
  });

  function openPanelCommon() {
    if (document.getElementById('live-center-panel')?.classList.contains('active')) {
      document.getElementById('btn-live-center-close')?.click();
    } else {
      document.getElementById('live-status-pill')?.classList.add('hidden');
      document.getElementById('live-radar-player')?.classList.add('hidden');
    }
    document.getElementById('menu')?.classList.add('route-planner-open');
    events.emit(EVENTS.MENU_COLLAPSE_RIGHT);
    routePlannerPanel?.classList.remove('collapsed');
    routePlannerPanel?.classList.add('active');
    routePlannerPanel?.setAttribute('aria-hidden', 'false');
    document.getElementById('btn-search-open-planner')?.classList.add('active');
  }

  function openInlineRoutePlanner(destination) {
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = false;
    colorSeqRef.value = 0;
    const p1 = { type: 'start', place: null }; assignPointColor(p1, null, null, colorSeqRef);
    const p2 = { type: 'destination', place: destination }; assignPointColor(p2, p1, null, colorSeqRef);
    inlineRouteState = { points: [p1, p2], mode: null };
    openPanelCommon();
    if (routePlannerStats) routePlannerStats.textContent = '';
    renderInlineRouteMarkers();
    scheduleInlineRouteCalculation();
  }

  function openInlineRoutePlannerFromStart(start) {
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    colorSeqRef.value = 0;
    const p1 = { type: 'start', place: start }; assignPointColor(p1, null, null, colorSeqRef);
    inlineRouteState = { points: [p1], mode: null };
    openPanelCommon();
    if (routePlannerStats) routePlannerStats.textContent = '';
    renderInlineRouteMarkers();
    return p1;
  }

  function openEmptyRoutePlanner() {
    events.emit(EVENTS.PLAYBACK_CLOSE);
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    colorSeqRef.value = 0;
    if (!inlineRouteState.points.length) {
      const p1 = { type: 'start', place: null }; assignPointColor(p1, null, null, colorSeqRef);
      const p2 = { type: 'destination', place: null }; assignPointColor(p2, p1, null, colorSeqRef);
      inlineRouteState.points = [p1, p2];
    }
    openPanelCommon();
    if (routePlannerStats) routePlannerStats.textContent = '';
    renderInlineRouteMarkers();
  }

  function closeInlineRoutePlanner() {
    // Trasa liczona w chwili zamknięcia nie może pojawić się na mapie po zamknięciu planera.
    clearTimeout(inlineRouteCalculationTimer);
    abortActiveRouteCalculation();
    inlineRouteCalculationId++;
    routePlannerPanel?.classList.remove('active', 'collapsed');
    routePlannerPanel?.setAttribute('aria-hidden', 'true');
    document.getElementById('menu')?.classList.remove('route-planner-open');
    if (routeStartSuggestions) routeStartSuggestions.innerHTML = '';
    layerRenderer.clearInlineRouteLayer();
    layerRenderer.clearInlineRouteMarkers();
    layerRenderer.clearAvoidMarkersAndZones();
    routeAvoidPoints = [];
    avoidControls.resetPickingState();
    inlineRouteState.points = [];
    lastCalculatedPlannedRoute = null;
    syncNavButtonsState();
    colorSeqRef.value = 0;
    renderInlineRouteMarkers();
    avoidControls.renderAvoidPointsUI();
    if (routePlannerStats) routePlannerStats.textContent = '';
    clearRouteAlternativesCards(routeAlternativesContainer);
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    if (routeGoogleOutput) routeGoogleOutput.style.display = 'none';
    if (routeImportFeedback) routeImportFeedback.textContent = '';
    document.getElementById('btn-search-open-planner')?.classList.remove('active');
  }

  function setImportFeedback(msg, isError = false) {
    if (!routeImportFeedback) return;
    clearTimeout(importFeedbackTimer);
    routeImportFeedback.textContent = msg;
    routeImportFeedback.classList.toggle('error', isError);
    if (!isError && msg) importFeedbackTimer = setTimeout(() => { routeImportFeedback.textContent = ''; }, 4000);
  }

  function loadRouteFromGoogleMapsUrl(rawInput) {
    const coords = parseGoogleMapsRouteUrl(rawInput);
    if (coords.length < 2) {
      setImportFeedback('Nie znaleziono poprawnych współrzędnych w podanym linku (wymagane min. 2 punkty).', true);
      return false;
    }
    colorSeqRef.value = 0;
    inlineRouteState = {
      points: coords.map((c, idx) => {
        const type = idx === 0 ? 'start' : idx === coords.length - 1 ? 'destination' : 'stop';
        const lat = parseFloat(Number(c.lat).toFixed(7));
        const lon = parseFloat(Number(c.lon).toFixed(7));
        const pt = { type, place: { lon, lat, name: `${lat.toFixed(5)}, ${lon.toFixed(5)}`, display_name: `${lat.toFixed(5)}, ${lon.toFixed(5)}` } };
        assignPointColor(pt, null, null, colorSeqRef);
        return pt;
      }),
      mode: null
    };
    openPanelCommon();
    const backBtn = document.getElementById('btn-route-back-to-location');
    if (backBtn) backBtn.hidden = true;
    if (routeStartSuggestions) routeStartSuggestions.innerHTML = '';
    layerRenderer.clearInlineRouteLayer();
    renderInlineRouteMarkers();
    layerRenderer.fitBoundsToCoords(coords, { padding: 90, maxZoom: 15 });
    inlineRouteState.points.forEach((pt) => geocoder.reverseGeocodeInlinePoint(pt));
    scheduleInlineRouteCalculation();
    updateGoogleMapsOutputIfVisible();
    setImportFeedback(`Wczytano trasę z ${coords.length} punktów.`, false);
    return true;
  }

  const getPlannedRouteData = () => extractPlannedRouteExportData(lastCalculatedPlannedRoute, inlineRouteState.points);

  function getActiveRouteForNavigation() {
    if (!lastCalculatedPlannedRoute?.coordinates?.length || lastCalculatedPlannedRoute.coordinates.length < 2) return null;
    return {
      coordinates: lastCalculatedPlannedRoute.coordinates,
      distanceM: Number(lastCalculatedPlannedRoute.distance) || 0,
      durationS: Number(lastCalculatedPlannedRoute.duration) || 0,
      steps: Array.isArray(lastCalculatedPlannedRoute.steps) ? lastCalculatedPlannedRoute.steps : [],
      points: Array.isArray(lastCalculatedPlannedRoute.points) ? lastCalculatedPlannedRoute.points : [],
      cameras: Array.isArray(lastCalculatedPlannedRoute.cameras) ? lastCalculatedPlannedRoute.cameras : [],
      isAuto: Boolean(lastCalculatedPlannedRoute.isAuto)
    };
  }

  async function recalculateFromCurrentPosition(lon, lat) {
    const numLon = Number(lon); const numLat = Number(lat);
    if (!Number.isFinite(numLon) || !Number.isFinite(numLat)) return null;
    if (inlineRouteState.points.filter((p) => p?.place).length < 2) return null;
    inlineRouteState.points[0].place = {
      lon: numLon, lat: numLat, name: `${numLat.toFixed(5)}, ${numLon.toFixed(5)}`, display_name: 'Aktualna pozycja GPS'
    };
    normalizePointTypes(inlineRouteState.points);
    layerRenderer.renderMapMarkersOnly(inlineRouteState.points);
    await calculateInlineRoute(false);
    return getActiveRouteForNavigation();
  }

  bindRouteContextAndExport({
    map, routePlannerPanel, routePlannerStats, inlineContextMenu, mapContextMenu,
    routeGoogleOutput, routeGoogleUrl, btnRouteGoogleMaps, btnCopyGoogleUrl, routeGoogleFeedback,
    btnRouteImportClipboard, colorSeqRef,
    getPoints: () => inlineRouteState.points,
    getLastCalculatedRoute: () => lastCalculatedPlannedRoute,
    avoidControls, geocoder, renderInlineRouteMarkers, scheduleInlineRouteCalculation,
    openInlineRoutePlannerFromStart, openEmptyRoutePlanner, closeInlineRoutePlanner,
    loadRouteFromGoogleMapsUrl, setImportFeedback, getPlannedRouteData
  });

  btnRouteStartNav?.addEventListener('click', () => events.emit(EVENTS.NAV_START, { simulate: false }));
  btnRouteSimNav?.addEventListener('click', () => events.emit(EVENTS.NAV_START, { simulate: true }));

  avoidControls.setupAdvancedRouteControlsUI();
  mountSavedItemsPlannerUI({
    placesBar: document.getElementById('route-saved-places-bar'),
    routesSection: document.getElementById('route-saved-routes-section'),
    btnSaveRoute: document.getElementById('btn-route-save-current'),
    getRouteState: () => ({ points: inlineRouteState.points, preferences: routePreferences, avoidPoints: routeAvoidPoints, lastRoute: lastCalculatedPlannedRoute }),
    onSelectSavedPlace: (pl) => {
      const place = { name: pl.name, display_name: pl.name, lat: pl.lat, lon: pl.lon };
      const emptyIdx = inlineRouteState.points.findIndex((p) => !p?.place);
      const targetIdx = emptyIdx !== -1 ? emptyIdx : Math.max(1, inlineRouteState.points.length - 1);
      if (!inlineRouteState.points.length) openInlineRoutePlannerFromStart(place);
      else {
        if (!inlineRouteState.points[targetIdx]) inlineRouteState.points.push({ type: 'destination', place });
        else inlineRouteState.points[targetIdx].place = place;
        normalizePointTypes(inlineRouteState.points);
        renderInlineRouteMarkers();
        scheduleInlineRouteCalculation();
      }
    },
    onLoadSavedRoute: (rt) => {
      const wps = Array.isArray(rt?.waypoints) ? rt.waypoints : [];
      if (wps.length < 2) return;
      colorSeqRef.value = 0;
      inlineRouteState = {
        points: wps.map((w, idx) => {
          const type = idx === 0 ? 'start' : idx === wps.length - 1 ? 'destination' : 'stop';
          const pt = { type, place: { name: w.name, display_name: w.display_name || w.name, lat: Number(w.lat), lon: Number(w.lon) } };
          assignPointColor(pt, null, null, colorSeqRef);
          return pt;
        }),
        mode: null
      };
      openPanelCommon();
      avoidControls.applySavedPreferences(rt.preferences, rt.avoid_points);
      renderInlineRouteMarkers();
      layerRenderer.fitBoundsToCoords(wps, { padding: 80, maxZoom: 15 });
      scheduleInlineRouteCalculation();
    }
  });
  events.on(EVENTS.ROUTE_DESTINATION_SELECTED, openInlineRoutePlanner);
  events.on(EVENTS.ROUTE_LOAD_GOOGLE_URL, loadRouteFromGoogleMapsUrl);
  events.on(EVENTS.ROUTE_OPEN_EMPTY, openEmptyRoutePlanner);
  events.on(EVENTS.ROUTE_CLOSE, closeInlineRoutePlanner);
  events.on(EVENTS.PROFILE_CHANGED, avoidControls.syncAvoidanceFromStorage);

  const storedDest = readJSON('nnaper-route-destination', null);
  if (storedDest) { removeKey('nnaper-route-destination'); openInlineRoutePlanner(storedDest); }

  function loadOfflineRouteDirect(savedRoute) {
    if (!savedRoute || !Array.isArray(savedRoute.coordinates) || savedRoute.coordinates.length < 2) return false;
    clearTimeout(inlineRouteCalculationTimer);
    abortActiveRouteCalculation();
    inlineRouteCalculationId++;
    const pts = Array.isArray(savedRoute.points) ? savedRoute.points : [];
    colorSeqRef.value = 0;
    inlineRouteState = {
      points: pts.length >= 2
        ? pts.map((p, idx) => {
          const type = idx === 0 ? 'start' : idx === pts.length - 1 ? 'destination' : 'stop';
          const pt = { type, place: { name: p.name || p.display_name || 'Punkt', display_name: p.display_name || p.name || 'Punkt', lat: Number(p.lat), lon: Number(p.lon) } };
          assignPointColor(pt, null, null, colorSeqRef);
          return pt;
        })
        : [
          { type: 'start', place: { name: savedRoute.start_label || 'Start', display_name: savedRoute.start_label || 'Start', lat: savedRoute.coordinates[0][1], lon: savedRoute.coordinates[0][0] } },
          { type: 'destination', place: { name: savedRoute.end_label || 'Cel', display_name: savedRoute.end_label || 'Cel', lat: savedRoute.coordinates[savedRoute.coordinates.length - 1][1], lon: savedRoute.coordinates[savedRoute.coordinates.length - 1][0] } }
        ],
      mode: null
    };
    openPanelCommon();
    clearRouteAlternativesCards(routeAlternativesContainer);
    renderInlineRouteMarkers();
    const legs = [{ distance_m: savedRoute.distance_m, duration_s: savedRoute.duration_s, coordinates: savedRoute.coordinates }];
    const segmentRoutes = layerRenderer.renderCalculatedLegs(legs, false, inlineRouteState.points);
    layerRenderer.fitBoundsToCoords(savedRoute.coordinates, { padding: 80, maxZoom: 15 });
    briefing.renderRouteStatsWithFuel(savedRoute.distance_m, savedRoute.duration_s, 'Tryb offline (zapisana trasa)', savedRoute.coordinates, inlineRouteCalculationId);
    lastCalculatedPlannedRoute = {
      points: inlineRouteState.points.map((p) => p.place),
      segmentRoutes,
      coordinates: savedRoute.coordinates,
      steps: Array.isArray(savedRoute.steps) ? savedRoute.steps : [],
      cameras: Array.isArray(savedRoute.cameras) ? savedRoute.cameras : [],
      distance: Number(savedRoute.distance_m) || 0,
      duration: Number(savedRoute.duration_s) || 0,
      isAuto: false
    };
    syncNavButtonsState();
    return true;
  }

  mountOfflineRoutesUI({
    btnSaveOffline: btnRouteSaveOffline,
    sectionEl: routeOfflineSection,
    getActiveRoute: () => lastCalculatedPlannedRoute,
    onLoadOfflineRoute: loadOfflineRouteDirect
  });

  return { openInlineRoutePlanner, openEmptyRoutePlanner, closeInlineRoutePlanner, loadRouteFromGoogleMapsUrl, loadOfflineRouteDirect, getActiveRouteForNavigation, recalculateFromCurrentPosition };
}
