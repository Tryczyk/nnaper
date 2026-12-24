import { apiJson } from '../../core/api.js';
import { events, EVENTS } from '../../core/events.js';
import { isAuthenticated } from '../auth/session.js';

export const ICON_PRESETS = [
  { id: 'home', label: 'Dom', glyph: 'D' },
  { id: 'work', label: 'Praca', glyph: 'P' },
  { id: 'star', label: 'Ulubione', glyph: '*' },
  { id: 'parking', label: 'Parking', glyph: 'P' },
  { id: 'fuel', label: 'Paliwo', glyph: 'F' },
  { id: 'pin', label: 'Punkt', glyph: '•' }
];

let cachedPlaces = [];
let cachedRoutes = [];
let cacheLoadedForUser = false;

export function getCachedSavedPlaces() {
  return cachedPlaces.slice();
}

export function getCachedSavedRoutes() {
  return cachedRoutes.slice();
}

export function isSavedItemsCacheLoaded() {
  return cacheLoadedForUser;
}

export function resetSavedItemsCacheForTests() {
  cachedPlaces = [];
  cachedRoutes = [];
  cacheLoadedForUser = false;
}

export function iconGlyph(icon) {
  return ICON_PRESETS.find((p) => p.id === icon)?.glyph || '•';
}

export function normalizeSavedRoutePayload(name, routePoints, routePreferences, avoidPoints, lastRoute) {
  const waypoints = (Array.isArray(routePoints) ? routePoints : [])
    .filter((p) => p?.place && Number.isFinite(Number(p.place.lat)) && Number.isFinite(Number(p.place.lon)))
    .map((p) => ({
      name: String(p.place.name || p.place.display_name || `${Number(p.place.lat).toFixed(4)}, ${Number(p.place.lon).toFixed(4)}`).slice(0, 160),
      display_name: String(p.place.display_name || p.place.name || '').slice(0, 220),
      lat: Number(p.place.lat),
      lon: Number(p.place.lon)
    }));

  return {
    name: String(name || '').trim().slice(0, 120),
    waypoints,
    preferences: routePreferences ? { ...routePreferences } : {},
    avoid_points: Array.isArray(avoidPoints) ? avoidPoints.map((a) => ({
      lon: Number(a.lon),
      lat: Number(a.lat),
      radius_m: Number(a.radius_m) || 300
    })) : [],
    distance_m: Number(lastRoute?.distance || 0),
    duration_s: Number(lastRoute?.duration || 0)
  };
}

export async function fetchSavedPlaces() {
  if (!isAuthenticated()) {
    cachedPlaces = [];
    return [];
  }
  const data = await apiJson('/api/saved/places', { method: 'GET' });
  cachedPlaces = Array.isArray(data?.places) ? data.places : [];
  return cachedPlaces.slice();
}

export async function fetchSavedRoutes() {
  if (!isAuthenticated()) {
    cachedRoutes = [];
    return [];
  }
  const data = await apiJson('/api/saved/routes', { method: 'GET' });
  cachedRoutes = Array.isArray(data?.routes) ? data.routes : [];
  return cachedRoutes.slice();
}

export async function refreshSavedItemsCache() {
  if (!isAuthenticated()) {
    cachedPlaces = [];
    cachedRoutes = [];
    cacheLoadedForUser = false;
    return { places: [], routes: [] };
  }
  const [places, routes] = await Promise.all([fetchSavedPlaces(), fetchSavedRoutes()]);
  cacheLoadedForUser = true;
  return { places, routes };
}

export async function createSavedPlace(payload) {
  const data = await apiJson('/api/saved/places', { method: 'POST', json: payload });
  if (data?.place) {
    cachedPlaces = [data.place, ...cachedPlaces.filter((p) => p.place_id !== data.place.place_id)];
    events.emit(EVENTS.SAVED_ITEMS_UPDATED);
  }
  return data?.place || null;
}

export async function deleteSavedPlace(placeId) {
  await apiJson(`/api/saved/places/${encodeURIComponent(placeId)}`, { method: 'DELETE' });
  cachedPlaces = cachedPlaces.filter((p) => p.place_id !== placeId);
  events.emit(EVENTS.SAVED_ITEMS_UPDATED);
}

export async function createSavedRoute(payload) {
  const data = await apiJson('/api/saved/routes', { method: 'POST', json: payload });
  if (data?.route) {
    cachedRoutes = [data.route, ...cachedRoutes.filter((r) => r.route_id !== data.route.route_id)];
    events.emit(EVENTS.SAVED_ITEMS_UPDATED);
  }
  return data?.route || null;
}

export async function deleteSavedRoute(routeId) {
  await apiJson(`/api/saved/routes/${encodeURIComponent(routeId)}`, { method: 'DELETE' });
  cachedRoutes = cachedRoutes.filter((r) => r.route_id !== routeId);
  events.emit(EVENTS.SAVED_ITEMS_UPDATED);
}
