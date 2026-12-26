import './styles/index.css';

import { events, EVENTS } from './core/events.js';
import { purgeLegacyTokens } from './core/storage.js';
import { initAuthPanel } from './features/auth/auth-panel.js';
import { isAuthenticated, verifySession } from './features/auth/session.js';
import { initSettingsModal } from './features/auth/settings-modal.js';
import { initShareViewer } from './features/auth/share-viewer.js';
import { initDiscoveryManager } from './features/discovery/discovery-manager.js';
import { initExportManager } from './features/export/export-manager.js';
import { initLiveManager } from './features/live/live-manager.js';
import { initLeftPanelShell } from './features/panel/LeftPanelShell.jsx';
import { initMeasureManager } from './features/measure/measure-manager.js';
import { initNavigationManager } from './features/navigation/navigation-manager.js';
import { initParserManager } from './features/parser/parser-manager.js';
import { initPlaybackManager } from './features/playback/playback-manager.js';
import { initTripsJournal } from './features/playback/trips-journal.jsx';
import { initBadges } from './features/stats/badges.jsx';
import { initPeriodSummary } from './features/stats/period-summary.jsx';
import { initRefuelLog } from './features/stats/refuel-log.jsx';
import { initRouteManager } from './features/routing/route-manager.js';
import { BasemapControl } from './map/basemap-control.js';
import { createBasemapController } from './map/basemap-mode.js';
import { createGeolocationController } from './map/geolocation.js';
import { createFogOfWarController } from './map/fog-of-war.js';
import { createHeatmapController } from './map/heatmap.js';
import {
  setBaseStyleRef,
  setup3DControls,
  syncPresetsFromServer
} from './map/layer-config.js';
import { createLayerTreeController } from './map/layer-tree.js';
import { createMap, initDrawers } from './map/map-init.js';
import { initMobileNav } from './map/mobile-nav.js';
import { initPoiInspector } from './map/poi-popup.js';
import { initSearchBar } from './map/search-bar.js';
import { createStyleStudioController } from './map/style-studio.js';
import { hydrateNativeBridge, isNativePlatform } from './mobile/native-bridge.js';
import { initNetworkIndicator } from './mobile/network-indicator.js';

async function bootstrap() {
  // Remove any legacy localStorage auth tokens from older builds (web uses HttpOnly cookie, native uses Preferences).
  purgeLegacyTokens();

  let mobileNav = null;
  let navigationManager = null;
  await hydrateNativeBridge({
    onBackButton: () => {
      if (navigationManager?.isTurnListOpen?.()) {
        navigationManager.closeTurnList();
        return true;
      }
      if (navigationManager?.isActive?.()) {
        navigationManager.stopNavigation();
        return true;
      }
      const openBackdrop = Array.from(document.querySelectorAll('.export-modal-backdrop, #discovery-modal')).find(
        (el) => el.style.display && el.style.display !== 'none'
      );
      if (openBackdrop) {
        openBackdrop.querySelector('.export-close-btn, .discovery-close-btn, [aria-label="Zamknij"]')?.click();
        return true;
      }
      if (mobileNav?.isAnyOverlayOpen?.()) {
        mobileNav.closeAllDrawers();
        mobileNav.syncUI();
        return true;
      }
      return false;
    }
  });

  let styleStudio = null;
  let measureManager = null;
  let searchBar = null;
  let layerTree = null;

  const { map, baseStyle } = createMap({
    onToggleStyleStudio: () => styleStudio?.toggle(),
    onToggleMeasure: () => measureManager?.toggle()
  });
  setBaseStyleRef(baseStyle);
  const basemap = createBasemapController(map);
  map.addControl(new BasemapControl(basemap), 'bottom-right');

  const drawers = initDrawers({
    isStyleStudioOpen: () => Boolean(styleStudio?.isOpen()),
    closeStyleStudio: (shouldCollapse) => styleStudio?.close(shouldCollapse),
    closeLocationDetails: (restoreCamera) => searchBar?.closeLocationDetails(restoreCamera)
  });

  const geolocation = createGeolocationController(map);

  const heatmap = createHeatmapController(map, {
    onHeatmapDisabled: () => layerTree?.updateTrackFilters(),
    getActiveSelectedDays: () => layerTree?.getActiveSelectedDays() || []
  });

  createFogOfWarController(map, {
    getActiveSelectedDays: () => layerTree?.getActiveSelectedDays() || []
  });

  layerTree = createLayerTreeController(map, {
    isHeatmapActive: () => heatmap.isActive(),
    getCurrentStudioLayerId: () => styleStudio?.getCurrentLayerId() ?? null
  });

  styleStudio = createStyleStudioController(map, {
    updateTrackPaintProperty: (prop, val) => layerTree.updateTrackPaintProperty(prop, val),
    syncTreeUI: () => layerTree.syncTreeUI('tree-container')
  });

  setup3DControls(map, { resetPitchOnMap3D: true });
  initLiveManager(map, { isStyleStudioOpen: () => Boolean(styleStudio?.isOpen()), wind: basemap.wind, vehicles: basemap.vehicles, vehicleFollow: basemap.vehicleFollow });
  initLeftPanelShell({ styleStudio, drawers });
  initPoiInspector(map, { isStyleStudioOpen: () => Boolean(styleStudio?.isOpen()) });
  searchBar = initSearchBar(map, {
    expandMenu: drawers.expandMenu,
    collapseMenu: drawers.collapseMenu
  });

  initAuthPanel(map);
  initSettingsModal();
  initParserManager();

  const playback = initPlaybackManager(map, {
    getTrackBaseColor: () => layerTree.getTrackBaseColor()
  });

  const routeManager = initRouteManager(map, {
    locateUserOnMap: geolocation.locateUserOnMap
  });

  initExportManager({
    getSelectedPlaybackDay: () => playback.getSelectedPlaybackDay(),
    getActiveSelectedDays: () => layerTree.getActiveSelectedDays()
  });

  initDiscoveryManager(map);
  initTripsJournal(map);
  initPeriodSummary();
  initBadges();
  initRefuelLog();
  initShareViewer(map);
  measureManager = initMeasureManager(map);
  mobileNav = initMobileNav({ drawers });
  navigationManager = initNavigationManager(map, { routeManager, mobileNav, drawers });
  initNetworkIndicator();

  const initMapTree = () => {
    layerTree.autoBuildTree();
  };
  if (map.isStyleLoaded()) {
    initMapTree();
  } else {
    map.once('load', initMapTree);
  }

  events.on(EVENTS.AUTH_CHANGED, () => {
    if (isAuthenticated()) {
      syncPresetsFromServer().catch(() => {});
    }
  });

  verifySession()
    .then(() => {
      if (isAuthenticated()) {
        return syncPresetsFromServer().catch(() => {});
      }
      return null;
    })
    .catch(() => {});

  if (!isNativePlatform() && 'serviceWorker' in navigator && window.isSecureContext) {
    window.addEventListener(
      'load',
      () => {
        navigator.serviceWorker.register('/web/sw.js', { scope: '/web/' }).catch(() => {});
      },
      { once: true }
    );
  }
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', bootstrap, { once: true });
} else {
  bootstrap();
}
