import { absoluteApiUrl } from '../core/api.js';
import { events, EVENTS } from '../core/events.js';
import { writeString } from '../core/storage.js';
import { getActiveProfileId } from '../features/auth/session.js';
import { setTrackPaintUpdater } from './layer-config.js';

export function createTrackLayersController(state, { map, isHeatmapActive }) {
  const trackLayerIds = new Set(['GPS / Ślad trasy', 'GPS / Ślad trasy / linie']);

  function buildTrackTilesUrl(days) {
    const params = new URLSearchParams({
      days,
      mode: 'raw',
      v: String(state.trackTilesVersion)
    });
    const profileId = getActiveProfileId();
    if (profileId) params.set('profile_id', profileId);
    return `${absoluteApiUrl('/api/track/{z}/{x}/{y}.pbf')}?${params.toString()}`;
  }

  function ensureBaseTrackLayers() {
    if (!map) return;
    if (!map.getSource('gps-track')) {
      map.addSource('gps-track', {
        type: 'vector',
        tiles: [buildTrackTilesUrl('__none__')],
        minzoom: 0,
        maxzoom: 18
      });
    }
    if (!map.getLayer('GPS / Ślad trasy / linie')) {
      map.addLayer({
        id: 'GPS / Ślad trasy / linie',
        source: 'gps-track',
        'source-layer': 'gps-track',
        type: 'line',
        layout: {
          'line-join': 'round',
          'line-cap': 'round',
          visibility: 'none'
        },
        paint: {
          'line-color': state.trackBaseColor,
          'line-width': ['interpolate', ['linear'], ['zoom'], 8, 1.8, 12, 2.5, 15, 3.2, 18, 4.0],
          'line-opacity': 0.92
        }
      });
    }
    if (!map.getLayer('GPS / Ślad trasy')) {
      map.addLayer({
        id: 'GPS / Ślad trasy',
        source: 'gps-track',
        'source-layer': 'gps-track',
        type: 'circle',
        layout: { visibility: 'none' },
        paint: {
          'circle-color': state.trackBaseColor,
          'circle-radius': 4.5,
          'circle-stroke-width': 0,
          'circle-stroke-color': state.trackBaseColor,
          'circle-pitch-alignment': 'map',
          'circle-pitch-scale': 'viewport'
        }
      });
    }
  }

  function updateTrackColors() {
    trackLayerIds.forEach((layerId) => {
      if (!map.getLayer(layerId)) return;
      if (layerId.endsWith('/ linie')) {
        map.setPaintProperty(layerId, 'line-color', state.trackBaseColor);
      } else {
        map.setPaintProperty(layerId, 'circle-color', state.trackBaseColor);
        map.setPaintProperty(layerId, 'circle-stroke-color', state.trackBaseColor);
      }
    });
  }

  function updateTrackPaintProperty(property, value) {
    if (property === 'circle-color' || property === 'circle-stroke-color' || property === 'line-color') {
      if (typeof value === 'string' && value.startsWith('#')) {
        state.trackBaseColor = value;
        writeString('nnaper_track_color', state.trackBaseColor);
      }
      updateTrackColors();
      return;
    }
    trackLayerIds.forEach((layerId) => {
      if (!map.getLayer(layerId)) return;
      const isLine = layerId.endsWith('/ linie');
      try {
        if (property === 'circle-radius') {
          map.setPaintProperty(layerId, isLine ? 'line-width' : 'circle-radius', value);
        } else if (property === 'circle-stroke-width' || property === 'circle-stroke-color') {
          if (!isLine) map.setPaintProperty(layerId, property, value);
        } else if (property === 'line-width') {
          if (isLine) map.setPaintProperty(layerId, 'line-width', value);
        } else {
          map.setPaintProperty(layerId, property, value);
        }
      } catch {}
    });
  }

  setTrackPaintUpdater(updateTrackPaintProperty);

  function syncGpsMasterCheckbox() {
    const cb = state.gpsMasterCheckbox;
    if (!cb) return;
    const days = Array.from(state.dayNodesRegistry.values());
    if (days.length === 0) {
      cb.checked = false;
      cb.indeterminate = false;
      return;
    }
    const fullyChecked = days.filter((d) => d.dayHeader.checkbox.checked && !d.dayHeader.checkbox.indeterminate).length;
    const anyActive = days.some((d) => d.dayHeader.checkbox.checked || d.dayHeader.checkbox.indeterminate);
    cb.checked = fullyChecked === days.length;
    cb.indeterminate = !cb.checked && anyActive;
  }

  function getEffectiveActiveDaysParam() {
    if (state.gpsMasterCheckbox && state.gpsMasterCheckbox.checked && !state.gpsMasterCheckbox.indeterminate) {
      return 'all';
    }
    if (state.dayNodesRegistry.size === 0) {
      return state.gpsMasterDesiredState === true ? 'all' : '__none__';
    }

    let hasAnyChecked = false;
    for (const dayItem of state.dayNodesRegistry.values()) {
      const cb = dayItem.dayHeader.checkbox;
      if (cb.checked || cb.indeterminate) {
        hasAnyChecked = true;
        break;
      }
    }
    if (!hasAnyChecked) return '__none__';

    const yearsMap = new Map();
    for (const [dateStr, dayItem] of state.dayNodesRegistry.entries()) {
      const cb = dayItem.dayHeader.checkbox;
      const isChecked = cb.checked || cb.indeterminate;
      const parts = dateStr.split('-');
      const year = parts[0];
      const month = parts.length > 1 ? `${parts[0]}-${parts[1]}` : 'None';
      if (!yearsMap.has(year)) yearsMap.set(year, new Map());
      const monthsMap = yearsMap.get(year);
      if (!monthsMap.has(month)) monthsMap.set(month, []);
      monthsMap.get(month).push({ dateStr, isChecked });
    }

    const queryTokens = [];
    for (const [year, monthsMap] of yearsMap.entries()) {
      let yearTotal = 0;
      let yearChecked = 0;
      for (const daysList of monthsMap.values()) {
        yearTotal += daysList.length;
        yearChecked += daysList.filter((d) => d.isChecked).length;
      }
      if (yearTotal > 0 && yearChecked === yearTotal && year !== 'None') {
        queryTokens.push(year);
      } else if (yearChecked > 0) {
        for (const [month, daysList] of monthsMap.entries()) {
          const checkedCount = daysList.filter((d) => d.isChecked).length;
          if (checkedCount === daysList.length && daysList.length > 0 && month !== 'None') {
            queryTokens.push(month);
          } else if (checkedCount > 0) {
            daysList.forEach((d) => {
              if (d.isChecked) queryTokens.push(d.dateStr);
            });
          }
        }
      }
    }
    return queryTokens.length === 0 ? '__none__' : queryTokens.join(',');
  }

  function getAllActiveTrackFilters() {
    const activeDays = [];
    const activeHours = [];
    const activeMinutes = [];
    const activeSeconds = [];
    let isAnyPartial = false;

    state.dayNodesRegistry.forEach((dayItem) => {
      const dayCb = dayItem.dayHeader.checkbox;
      if (!dayCb.checked && !dayCb.indeterminate) return;
      if (dayCb.checked && !dayCb.indeterminate) {
        activeDays.push(dayItem.dateStr);
        return;
      }
      isAnyPartial = true;
      if (dayItem.isLoaded) {
        dayItem.hours.forEach((hourObj) => {
          const hCb = hourObj.hourHeader.checkbox;
          const hVal = dayItem.dateStr === 'None' || hourObj.hour === 'None' ? 'None' : `${dayItem.dateStr}T${hourObj.hour}`;
          if (!hCb.checked && !hCb.indeterminate) return;
          if (hCb.checked && !hCb.indeterminate) {
            activeHours.push(hVal);
            return;
          }
          hourObj.minutes.forEach((minObj) => {
            const mCb = minObj.minuteHeader.checkbox;
            const mVal = hVal === 'None' || minObj.minute === 'None' ? 'None' : `${dayItem.dateStr}T${hourObj.hour}:${minObj.minute}`;
            if (!mCb.checked && !mCb.indeterminate) return;
            if (mCb.checked && !mCb.indeterminate) {
              activeMinutes.push(mVal);
              return;
            }
            minObj.seconds.forEach((secObj) => {
              if (secObj.secCheckbox.checked) activeSeconds.push(secObj.value);
            });
          });
        });
      } else if (dayCb.checked) {
        activeDays.push(dayItem.dateStr);
      }
    });

    return { activeDays, activeHours, activeMinutes, activeSeconds, isAnyPartial };
  }

  function scheduleTrackTilesUpdate() {
    if (state.updateTilesDebounceTimer) clearTimeout(state.updateTilesDebounceTimer);
    state.updateTilesDebounceTimer = setTimeout(() => {
      const nextDays = getEffectiveActiveDaysParam();
      if (nextDays !== state.lastActiveDaysParam) {
        updateTrackTilesSource(false);
      }
    }, 80);
  }

  function updateTrackFilters(skipTileSchedule = false) {
    ensureBaseTrackLayers();
    if (!skipTileSchedule) scheduleTrackTilesUpdate();

    const circleLayer = map.getLayer('GPS / Ślad trasy');
    const lineLayer = map.getLayer('GPS / Ślad trasy / linie');
    if (!circleLayer && !lineLayer) return;

    const daysParam = getEffectiveActiveDaysParam();
    if (daysParam === '__none__') {
      if (circleLayer) {
        map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
        map.setFilter('GPS / Ślad trasy', ['==', ['get', 'day'], '__NO_DAY_ACTIVE__']);
      }
      if (lineLayer) {
        map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
        map.setFilter('GPS / Ślad trasy / linie', ['==', ['get', 'day'], '__NO_DAY_ACTIVE__']);
      }
      return;
    }

    const { activeDays, activeHours, activeMinutes, activeSeconds, isAnyPartial } = getAllActiveTrackFilters();
    const suppressForHeatmap = Boolean(isHeatmapActive?.());

    if (suppressForHeatmap) {
      if (lineLayer) map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
      if (circleLayer) map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
    } else {
      if (lineLayer) map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
      if (circleLayer) {
        map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'visible');
        map.setPaintProperty('GPS / Ślad trasy', 'circle-opacity', 1.0);
        map.setPaintProperty('GPS / Ślad trasy', 'circle-stroke-opacity', 1.0);
        const curRadius = map.getPaintProperty('GPS / Ślad trasy', 'circle-radius') || 4.5;
        map.setPaintProperty('GPS / Ślad trasy', 'circle-radius', curRadius);
        map.setPaintProperty('GPS / Ślad trasy', 'circle-color', state.trackBaseColor);
        map.setPaintProperty('GPS / Ślad trasy', 'circle-stroke-color', state.trackBaseColor);
      }
    }

    if (isAnyPartial) {
      const conditions = [];
      if (activeDays.length > 0) conditions.push(['match', ['get', 'day'], activeDays, true, false]);
      if (activeHours.length > 0) conditions.push(['match', ['get', 'h'], activeHours, true, false]);
      if (activeMinutes.length > 0) conditions.push(['match', ['get', 'm'], activeMinutes, true, false]);
      if (activeSeconds.length > 0) {
        const minutesFromSeconds = Array.from(new Set(activeSeconds.map((s) => s.substring(0, 16))));
        conditions.push([
          'any',
          ['match', ['get', 's'], activeSeconds, true, false],
          ['match', ['get', 'm'], minutesFromSeconds, true, false]
        ]);
      }
      const activeFilter = conditions.length === 1 ? conditions[0] : (conditions.length > 1 ? ['any', ...conditions] : null);
      if (circleLayer) map.setFilter('GPS / Ślad trasy', activeFilter);
      if (lineLayer) map.setFilter('GPS / Ślad trasy / linie', activeFilter);
    } else {
      if (circleLayer) map.setFilter('GPS / Ślad trasy', null);
      if (lineLayer) map.setFilter('GPS / Ślad trasy / linie', null);
    }
  }

  function updateTrackTilesSource(force = false) {
    ensureBaseTrackLayers();
    state.trackTilesPendingForce = state.trackTilesPendingForce || force;
    clearTimeout(state.trackTilesDebounceTimer);
    state.trackTilesDebounceTimer = setTimeout(() => {
      const doForce = state.trackTilesPendingForce;
      state.trackTilesPendingForce = false;
      if (doForce) state.trackTilesVersion = Date.now();

      const daysParam = getEffectiveActiveDaysParam();
      const prevDays = state.lastActiveDaysParam;
      state.lastActiveDaysParam = daysParam;

      if (daysParam === '__none__') {
        if (doForce) state.lastTrackTilesUrl = '';
        updateTrackFilters(true);
      } else {
        const baseSrc = map.getSource('gps-track');
        const nextUrl = buildTrackTilesUrl(daysParam);
        if (baseSrc && typeof baseSrc.setTiles === 'function' && (doForce || nextUrl !== state.lastTrackTilesUrl)) {
          state.lastTrackTilesUrl = nextUrl;
          baseSrc.setTiles([nextUrl]);
        }
        updateTrackFilters(true);
      }

      if (doForce || daysParam !== prevDays) {
        events.emit(EVENTS.TRACK_FILTER_CHANGED, { days: daysParam });
      }
    }, 100);
  }

  return {
    ensureBaseTrackLayers,
    updateTrackColors,
    updateTrackPaintProperty,
    syncGpsMasterCheckbox,
    updateTrackFilters,
    updateTrackTilesSource
  };
}
