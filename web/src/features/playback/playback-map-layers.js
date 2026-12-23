import { localDateString } from '../../core/local-date.js';
import maplibregl from 'maplibre-gl';
import { renderSatellitesForPoint } from '../../map/satellites.js';

export function createPlaybackMapLayers(state, dom, { map, getTrackBaseColor, hud, onBackfillNeeded }) {
  function getLocalIndex(globalIdx = state.currentIndex) {
    return state.isStreamMode ? globalIdx - state.streamWindowOffset : globalIdx;
  }

  function getCurrentTrackPoint() {
    const lIdx = getLocalIndex();
    return lIdx >= 0 && lIdx < state.trackData.length ? state.trackData[lIdx] : null;
  }

  function ensurePlaybackCarLayers() {
    if (!map) return;
    if (!map.getSource('playback-car-source')) {
      map.addSource('playback-car-source', {
        type: 'geojson',
        data: { type: 'FeatureCollection', features: [] }
      });
    }
    if (!map.getLayer('playback-car-pulse')) {
      map.addLayer({
        id: 'playback-car-pulse',
        source: 'playback-car-source',
        type: 'circle',
        paint: {
          'circle-radius': 13,
          'circle-color': '#38bdf8',
          'circle-opacity': 0.25,
          'circle-stroke-width': 1.5,
          'circle-stroke-color': '#38bdf8',
          'circle-stroke-opacity': 0.7
        }
      });
    }
    if (!map.getLayer('playback-car-body')) {
      map.addLayer({
        id: 'playback-car-body',
        source: 'playback-car-source',
        type: 'circle',
        paint: {
          'circle-radius': 7.5,
          'circle-color': '#38bdf8',
          'circle-stroke-width': 2,
          'circle-stroke-color': '#0f172a'
        }
      });
    }
    if (!map.getLayer('playback-car-core')) {
      map.addLayer({
        id: 'playback-car-core',
        source: 'playback-car-source',
        type: 'circle',
        paint: { 'circle-radius': 3.2, 'circle-color': '#ffffff' }
      });
    }
  }

  function ensurePlaybackTrailLayers() {
    if (!map) return;
    if (!map.getSource('playback-trail-source')) {
      map.addSource('playback-trail-source', {
        type: 'geojson',
        data: { type: 'FeatureCollection', features: [] }
      });
    }
    const circleRef = map.getLayer('GPS / Ślad trasy');
    const baseColor = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-color')) || getTrackBaseColor?.() || '#06b6d4';
    const baseRadius = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-radius')) || 4.5;
    const strokeWidth = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-stroke-width')) || 0;
    const strokeColor = (circleRef && map.getPaintProperty('GPS / Ślad trasy', 'circle-stroke-color')) || baseColor;

    if (!map.getLayer('playback-trail-layer')) {
      const beforeLayer = map.getLayer('playback-car-pulse') ? 'playback-car-pulse' : undefined;
      map.addLayer({
        id: 'playback-trail-layer',
        type: 'circle',
        source: 'playback-trail-source',
        paint: {
          'circle-color': baseColor,
          'circle-radius': baseRadius,
          'circle-stroke-width': strokeWidth,
          'circle-stroke-color': strokeColor,
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      }, beforeLayer);
    } else {
      map.setPaintProperty('playback-trail-layer', 'circle-color', baseColor);
      map.setPaintProperty('playback-trail-layer', 'circle-radius', baseRadius);
      map.setPaintProperty('playback-trail-layer', 'circle-stroke-width', strokeWidth);
      map.setPaintProperty('playback-trail-layer', 'circle-stroke-color', strokeColor);
    }
  }

  function updatePlaybackTrail(force = false) {
    if (!map) return;
    ensurePlaybackTrailLayers();
    const trailSrc = map.getSource('playback-trail-source');
    if (!trailSrc) return;

    if (!dom.chkDropPoints?.checked) {
      if (state.lastTrailUpdatedIndex !== -1) {
        trailSrc.setData({ type: 'FeatureCollection', features: [] });
        state.lastTrailUpdatedIndex = -1;
      }
      return;
    }

    const currentGlobalIdx = state.isStreamMode ? state.currentIndex : getLocalIndex();
    if (currentGlobalIdx < 0) {
      trailSrc.setData({ type: 'FeatureCollection', features: [] });
      state.lastTrailUpdatedIndex = -1;
      return;
    }
    if (!force && currentGlobalIdx === state.lastTrailUpdatedIndex) return;

    const now = performance.now();
    if (!force && now - state.lastTrailUpdateTime < 80) {
      if (!state.trailThrottleTimer) {
        state.trailThrottleTimer = setTimeout(() => {
          state.trailThrottleTimer = null;
          updatePlaybackTrail(false);
        }, 80);
      }
      return;
    }

    if (state.trailThrottleTimer) {
      clearTimeout(state.trailThrottleTimer);
      state.trailThrottleTimer = null;
    }
    state.lastTrailUpdateTime = now;
    state.lastTrailUpdatedIndex = currentGlobalIdx;

    let coords = [];
    if (state.isStreamMode) {
      coords = state.streamCoordsHistory.slice(0, currentGlobalIdx + 1).filter(Boolean);
      if (coords.length <= currentGlobalIdx && !state.streamTrailBackfilling) {
        onBackfillNeeded?.(currentGlobalIdx);
      }
    } else {
      if (!state.dayCoordsCache.length && state.trackData.length) {
        state.dayCoordsCache = state.trackData.map((pt) => [pt.lon, pt.lat]);
      }
      coords = state.dayCoordsCache.slice(0, currentGlobalIdx + 1);
    }

    trailSrc.setData({
      type: 'FeatureCollection',
      features: coords.length ? [{ type: 'Feature', geometry: { type: 'MultiPoint', coordinates: coords } }] : []
    });
  }

  function updateSatellites(point) {
    if (!map) return;
    if (point?.satellites?.length > 0) state.lastKnownPlaybackSats = point.satellites;
    renderSatellitesForPoint(map, point, state.lastKnownPlaybackSats, dom.satViewSelect?.value || 'local');
  }

  function renderCarAt(localIdx, centerCamera = false) {
    if (!state.trackData[localIdx] || !map) return;
    const pt = state.trackData[localIdx];
    ensurePlaybackCarLayers();
    map.getSource('playback-car-source')?.setData({
      type: 'FeatureCollection',
      features: [{ type: 'Feature', geometry: { type: 'Point', coordinates: [pt.lon, pt.lat] } }]
    });

    if (centerCamera || dom.chkFollow?.checked) {
      const isZooming = (performance.now() - state.lastWheelScrollTime < 1000) || (typeof map.isZooming === 'function' && map.isZooming());
      if (isZooming && map.transform) {
        map.transform.center = maplibregl.LngLat.convert([pt.lon, pt.lat]);
        map.triggerRepaint();
      } else {
        map.jumpTo({ center: [pt.lon, pt.lat] });
      }
    }

    updatePlaybackTrail(false);

    if (dom.hudDist) dom.hudDist.textContent = `${(state.cumDistKm[localIdx] || 0).toFixed(2)} km`;
    if (dom.hudAvgSpeed) {
      const curAvg = localIdx >= 0 && state.cumSpeedSum[localIdx] > 0 ? state.cumSpeedSum[localIdx] / (localIdx + 1) : 0;
      dom.hudAvgSpeed.textContent = `${curAvg.toFixed(1)} km/h`;
    }
    if (dom.hudUniqueKm) dom.hudUniqueKm.textContent = `${(state.cumUniqueKm[localIdx] || 0).toFixed(2)} km`;

    const d = new Date(pt.timestamp);
    const validDate = !Number.isNaN(d.getTime());
    const dateStr = validDate ? localDateString(d) : '';
    const timeStr = validDate ? d.toTimeString().split(' ')[0] : (pt.timestamp || '--:--:--');
    if (dom.hudTime) {
      dom.hudTime.textContent = dateStr && (state.isStreamMode || state.currentLoadedDayStr === '0' || dom.selDay?.value === '0')
        ? `${timeStr} | ${dateStr}`
        : timeStr;
    }
    if (dom.hudSpeed) dom.hudSpeed.textContent = `${(Number(pt.speed_kmh) || 0).toFixed(1)} km/h`;
    if (dom.hudAltitude) {
      dom.hudAltitude.textContent = pt.altitude != null && !Number.isNaN(Number(pt.altitude)) ? `${Number(pt.altitude).toFixed(1)} m` : '-- m';
    }

    hud.updateGraphicalGForces(pt.g_x, pt.g_y, pt.g_z, localIdx);
    updateSatellites(pt);

    if (dom.slider && !state.isUserSeeking) {
      const maxIdx = Math.max(0, state.isStreamMode ? state.streamTotalCount - 1 : state.trackData.length - 1);
      if (Number(dom.slider.max) !== maxIdx) dom.slider.max = String(maxIdx);
      dom.slider.value = String(state.currentIndex);
    }
    if (dom.hudProgressInfo) {
      dom.hudProgressInfo.textContent = state.isStreamMode
        ? `${state.currentIndex + 1} / ${state.streamTotalCount} epok (buforowane)`
        : `${state.currentIndex + 1} / ${state.trackData.length} epok`;
    }
  }

  return {
    getLocalIndex,
    getCurrentTrackPoint,
    ensurePlaybackCarLayers,
    ensurePlaybackTrailLayers,
    updatePlaybackTrail,
    updateSatellites,
    renderCarAt
  };
}
