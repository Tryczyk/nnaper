export const EVENTS = Object.freeze({
  AUTH_CHANGED: 'auth:changed',
  AUTH_UNAUTHORIZED: 'auth:unauthorized',
  PROFILE_CHANGED: 'profile:changed',
  TRACKS_UPDATED: 'tracks:updated',
  EPOCHS_DELETED: 'epochs:deleted',
  TRACK_FILTER_CHANGED: 'track-filter:changed',
  LAYER_CONFIG_CHANGED: 'layer-config:changed',
  PRESETS_UPDATED: 'presets:updated',
  SAVED_ITEMS_UPDATED: 'saved:items-updated',
  ROUTE_DESTINATION_SELECTED: 'route:destination-selected',
  ROUTE_LOAD_GOOGLE_URL: 'route:load-google-url',
  ROUTE_OPEN_EMPTY: 'route:open-empty',
  ROUTE_CLOSE: 'route:close',
  ROUTE_CAMERAS_LOADED: 'route:cameras-loaded',
  NAV_START: 'nav:start',
  NAV_STOP: 'nav:stop',
  PLAYBACK_OPEN: 'playback:open',
  PLAYBACK_CLOSE: 'playback:close',
  TRIPS_OPEN: 'trips:open',
  REFUELS_OPEN: 'refuels:open',
  SUMMARY_OPEN: 'summary:open',
  BADGES_OPEN: 'badges:open',
  PARSER_OPEN: 'parser:open',
  SETTINGS_OPEN: 'settings:open',
  DISCOVERY_OPEN: 'discovery:open',
  EXPORT_OPEN: 'export:open',
  PLACE_DETAILS_SHOW: 'place:details-show',
  PLACE_DETAILS_CLOSE: 'place:details-close',
  MENU_COLLAPSE_LEFT: 'menu:collapse-left',
  MENU_EXPAND_LEFT: 'menu:expand-left',
  MENU_COLLAPSE_RIGHT: 'menu:collapse-right',
  MENU_EXPAND_RIGHT: 'menu:expand-right',
  MAP_POPUP_OPENED: 'map:popup-opened'
});

class EventBus {
  constructor() {
    this._listeners = new Map();
  }

  on(eventName, handler) {
    if (typeof handler !== 'function') return () => {};
    let set = this._listeners.get(eventName);
    if (!set) {
      set = new Set();
      this._listeners.set(eventName, set);
    }
    set.add(handler);
    return () => this.off(eventName, handler);
  }

  off(eventName, handler) {
    const set = this._listeners.get(eventName);
    if (!set) return;
    set.delete(handler);
    if (set.size === 0) this._listeners.delete(eventName);
  }

  emit(eventName, detail) {
    const set = this._listeners.get(eventName);
    if (!set) return;
    for (const handler of Array.from(set)) {
      try {
        handler(detail);
      } catch (err) {
        console.error(`[EventBus] Error in listener for "${eventName}":`, err);
      }
    }
  }
}

export const events = new EventBus();
