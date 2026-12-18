import { events, EVENTS } from '../core/events.js';
import { readString } from '../core/storage.js';
import {
  applyCustomizationsToMap,
  LAYER_STORAGE_KEY,
  sync3DButtonsUI
} from './layer-config.js';
import { createTrackLayersController } from './layer-tree-tracks.js';
import { createTimeFilterController } from './layer-tree-timefilter.js';
import { createTreeBuilder } from './layer-tree-builder.js';

export function createLayerTreeController(map, { isHeatmapActive, getCurrentStudioLayerId, onStudioOpen } = {}) {
  const state = {
    dayNodesRegistry: new Map(),
    allGpsDayCheckboxes: [],
    allGpsYearCheckboxes: [],
    gpsMasterCheckbox: null,
    gpsMasterDesiredState: null,
    trackBaseColor: readString('nnaper_track_color', '#06b6d4') || '#06b6d4',
    trackTilesVersion: Date.now(),
    lastActiveDaysParam: null,
    lastTrackTilesUrl: '',
    trackTilesDebounceTimer: null,
    trackTilesPendingForce: false,
    updateTilesDebounceTimer: null,
    datesTreeRequestSeq: 0,
    datesTreeAbortCtrl: null
  };

  const tracks = createTrackLayersController(state, { map, isHeatmapActive });

  let builder = null;
  function autoBuildTree() {
    tracks.ensureBaseTrackLayers();
    applyCustomizationsToMap(map);
    builder.buildLayerTree('tree-container');
    sync3DButtonsUI();
  }

  function resetTrackStateAndRebuild(forceTileRefresh = false) {
    state.dayNodesRegistry.clear();
    state.allGpsDayCheckboxes.length = 0;
    state.allGpsYearCheckboxes.length = 0;
    state.lastTrackTilesUrl = '';
    state.lastActiveDaysParam = null;
    if (forceTileRefresh) state.trackTilesVersion = Date.now();
    if (state.gpsMasterDesiredState !== true) {
      if (map.getLayer('GPS / Ślad trasy')) map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
      if (map.getLayer('GPS / Ślad trasy / linie')) map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
    }
    autoBuildTree();
  }

  const timeFilter = createTimeFilterController(state, {
    map,
    tracks,
    onResetRebuild: resetTrackStateAndRebuild
  });

  builder = createTreeBuilder({
    map,
    getCurrentStudioLayerId,
    onStudioOpen,
    timeFilter
  });

  function getActiveSelectedDays() {
    const days = [];
    state.dayNodesRegistry.forEach((item, dateStr) => {
      if ((item.dayHeader.checkbox.checked || item.dayHeader.checkbox.indeterminate) && /^\d{4}-\d{2}-\d{2}$/.test(dateStr)) {
        days.push(dateStr);
      }
    });
    return days;
  }

  events.on(EVENTS.AUTH_CHANGED, () => resetTrackStateAndRebuild(false));
  events.on(EVENTS.PROFILE_CHANGED, () => {
    builder.syncGroupOrderUI('tree-container');
    resetTrackStateAndRebuild(false);
  });
  events.on(EVENTS.TRACKS_UPDATED, () => resetTrackStateAndRebuild(true));
  events.on(EVENTS.LAYER_CONFIG_CHANGED, () => sync3DButtonsUI());

  if (typeof window !== 'undefined') {
    window.addEventListener('storage', (e) => {
      if (e.key === LAYER_STORAGE_KEY || e.key === 'nnaper_layer_groups_order') {
        applyCustomizationsToMap(map);
        builder.syncTreeUI('tree-container');
        builder.syncGroupOrderUI('tree-container');
        sync3DButtonsUI();
      }
    });
  }

  return {
    autoBuildTree,
    buildLayerTree: builder.buildLayerTree,
    syncTreeUI: builder.syncTreeUI,
    syncGroupOrderUI: builder.syncGroupOrderUI,
    updateTrackFilters: tracks.updateTrackFilters,
    updateTrackTilesSource: tracks.updateTrackTilesSource,
    updateTrackPaintProperty: tracks.updateTrackPaintProperty,
    getTrackBaseColor: () => state.trackBaseColor,
    getActiveSelectedDays,
    resetTrackStateAndRebuild
  };
}
