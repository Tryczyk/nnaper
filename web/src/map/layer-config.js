import { apiJson } from '../core/api.js';
import { events, EVENTS } from '../core/events.js';
import { readJSON, readString, removeKey, writeJSON, writeString } from '../core/storage.js';
import { getActiveProfileId, getCurrentUser, isAuthenticated } from '../features/auth/session.js';
import { getBasemapMode, hasCityBuildings, mergeLayerStyle, savedLayerStyle } from './basemap-state.js';
import { isVectorMode, SATELLITE_LAYER_ID } from './basemap-theme.js';

export const LAYER_STORAGE_KEY = 'nnaper_layer_customizations';
export const PRESETS_STORAGE_KEY = 'nnaper_custom_layer_presets';
export const BUILDINGS_3D_LAYER_ID = 'Budynki/Bryły 3D';

export const GLOBAL_LAYER_MIRROR = Object.freeze({
  'Drogi/Szybkiego ruchu/Autostrady': 'global-roads-motorway',
  'Drogi/Szybkiego ruchu/Ekspresówki': 'global-roads-expressway',
  'Drogi/Szybkiego ruchu/Węzły i łącznice': 'global-roads-ramps',
  'Drogi/Sieć podstawowa/Drogi krajowe': 'global-roads-primary',
  'Drogi/Sieć podstawowa/Wojewódzkie': 'global-roads-secondary',
  'Drogi/Sieć podstawowa/Powiatowe': 'global-roads-tertiary',
  'Drogi/Sieć lokalna/Osiedlowe i gminne': 'global-roads-minor',
  'Drogi/Sieć lokalna/Dojazdowe i parkingi': 'global-roads-service',
  'Drogi/Sieć lokalna/Gruntowe': 'global-roads-track',
  'Ruch alternatywny/Drogi rowerowe': 'global-alt-cycle',
  'Ruch alternatywny/Chodniki i deptaki': 'global-alt-foot',
  'Ruch alternatywny/Kolej i tramwaje': 'global-alt-rail',
  'Ruch alternatywny/Szlaki morskie': 'global-alt-ferry',
  'Granice i Etykiety/Granice administracyjne': 'global-boundary',
  'Granice i Etykiety/Nazwy ulic': 'global-labels-streets',
  'Granice i Etykiety/Miejscowości': 'global-labels-places',
  'Granice i Etykiety/Miasta': 'global-labels-cities'
});

export function syncGlobalMirrorVisibility(map, layerId, visibility) {
  const mirrorId = GLOBAL_LAYER_MIRROR[layerId];
  if (mirrorId && map?.getLayer?.(mirrorId)) {
    try { map.setLayoutProperty(mirrorId, 'visibility', visibility); } catch {}
  }
}

let baseStyleRef = null;
let trackPaintUpdater = null;

export function setBaseStyleRef(style) {
  baseStyleRef = style;
}

export function setTrackPaintUpdater(fn) {
  trackPaintUpdater = fn;
}

export const DEFAULT_LAYER_PRESETS = [
  {
    preset_id: 'default_standard',
    name: 'Domyślny',
    is_default: true,
    config: {
      version: 1,
      layers: {},
      categories: {
        Drogi: true,
        'Ruch alternatywny': true,
        'Punkty POI': true,
        'Infrastruktura drogowa': true,
        'Granice i Etykiety': true
      },
      settings3D: { map3D: false, buildings3D: false }
    }
  },
  {
    preset_id: 'default_road_safety',
    name: 'Bezpieczeństwo i Fotoradary',
    is_default: true,
    config: {
      version: 1,
      layers: {
        'Punkty POI/Miejsca kultu': { visibility: 'none' },
        'Punkty POI/Gastronomia': { visibility: 'none' },
        'Punkty POI/Sklepy i usługi': { visibility: 'none' },
        'Infrastruktura drogowa/Fotoradary': { visibility: 'visible' },
        'Infrastruktura drogowa/Kamery RedLight': { visibility: 'visible' },
        'Infrastruktura drogowa/Odcinkowe pomiary prędkości': { visibility: 'visible', lineWidth: 3.5 },
        'Infrastruktura drogowa/Sygnalizacja drogowa': { visibility: 'visible' },
        'Infrastruktura drogowa/Progi zwalniające': { visibility: 'visible' },
        'Infrastruktura drogowa/Przejścia dla pieszych': { visibility: 'visible' }
      },
      categories: {
        Drogi: true,
        'Ruch alternatywny': false,
        'Punkty POI': false,
        'Infrastruktura drogowa': true,
        'Granice i Etykiety': true
      },
      settings3D: { map3D: false, buildings3D: false }
    }
  },
  {
    preset_id: 'default_minimal_gps',
    name: 'Minimalistyczny',
    is_default: true,
    config: {
      version: 1,
      layers: {
        'Ruch alternatywny/Drogi rowerowe': { visibility: 'none' },
        'Ruch alternatywny/Chodniki i deptaki': { visibility: 'none' },
        'Punkty POI/Miejsca kultu': { visibility: 'none' },
        'Punkty POI/Gastronomia': { visibility: 'none' },
        'Punkty POI/Opieka zdrowotna': { visibility: 'none' },
        'Punkty POI/Sklepy i usługi': { visibility: 'none' },
        'Infrastruktura drogowa/Przejścia dla pieszych': { visibility: 'none' },
        'Infrastruktura drogowa/Progi zwalniające': { visibility: 'none' },
        'Infrastruktura drogowa/Sygnalizacja drogowa': { visibility: 'none' },
        'Drogi/Autostrady i ekspresówki': { color: '#334155', lineWidth: 2.2 },
        'Drogi/Drogi główne': { color: '#1e293b', lineWidth: 1.6 },
        'Drogi/Ulice osiedlowe': { color: '#1e293b', lineWidth: 1.0 }
      },
      categories: {
        Drogi: true,
        'Ruch alternatywny': false,
        'Punkty POI': false,
        'Infrastruktura drogowa': false,
        'Granice i Etykiety': true
      },
      settings3D: { map3D: false, buildings3D: false }
    }
  },
  {
    preset_id: 'default_city_poi_3d',
    name: 'Eksploracja Miasta',
    is_default: true,
    config: {
      version: 1,
      layers: {
        'Punkty POI/Miejsca kultu': { visibility: 'visible', circleRadius: 5.5 },
        'Punkty POI/Gastronomia': { visibility: 'visible', circleRadius: 5.5 },
        'Punkty POI/Opieka zdrowotna': { visibility: 'visible', circleRadius: 5.5 },
        'Punkty POI/Sklepy i usługi': { visibility: 'visible', circleRadius: 5.5 }
      },
      categories: {
        Drogi: true,
        'Ruch alternatywny': true,
        'Punkty POI': true,
        'Infrastruktura drogowa': true,
        'Granice i Etykiety': true
      },
      settings3D: { map3D: false, buildings3D: true }
    }
  }
];

export function getCustomPresets() {
  const parsed = readJSON(PRESETS_STORAGE_KEY, []);
  return Array.isArray(parsed) ? parsed : [];
}

function saveCustomPresetsLocal(list) {
  writeJSON(PRESETS_STORAGE_KEY, Array.isArray(list) ? list : []);
}

export function getAllPresets() {
  return [...DEFAULT_LAYER_PRESETS, ...getCustomPresets()];
}

export async function syncPresetsFromServer() {
  if (!isAuthenticated()) return getAllPresets();
  try {
    const data = await apiJson('/api/presets', { method: 'GET' });
    if (Array.isArray(data.presets)) {
      saveCustomPresetsLocal(data.presets);
    }
  } catch {}
  return getAllPresets();
}

export async function createCustomPreset(name) {
  const cleanName = String(name || '').trim();
  if (!cleanName) return null;
  const currentCfg = JSON.parse(JSON.stringify(getStoredConfig()));
  const presetObj = {
    preset_id: `custom_${Date.now()}`,
    name: cleanName,
    is_default: false,
    config: currentCfg,
    created_at: new Date().toISOString()
  };

  if (isAuthenticated()) {
    try {
      const data = await apiJson('/api/presets', {
        method: 'POST',
        json: { name: cleanName, config: currentCfg }
      });
      if (data?.preset?.preset_id) {
        presetObj.preset_id = data.preset.preset_id;
      }
    } catch {}
  }

  const list = getCustomPresets().filter((p) => p.name.toLowerCase() !== cleanName.toLowerCase());
  list.push(presetObj);
  saveCustomPresetsLocal(list);
  events.emit(EVENTS.PRESETS_UPDATED);
  return presetObj;
}

export async function deleteCustomPreset(presetId) {
  if (!presetId || String(presetId).startsWith('default_')) return false;
  if (isAuthenticated() && !String(presetId).startsWith('custom_')) {
    try {
      await apiJson(`/api/presets/${encodeURIComponent(presetId)}`, { method: 'DELETE' });
    } catch {}
  }
  const list = getCustomPresets().filter((p) => p.preset_id !== presetId);
  saveCustomPresetsLocal(list);
  events.emit(EVENTS.PRESETS_UPDATED);
  return true;
}

export function getStoredConfig() {
  const defaultCfg = {
    version: 1,
    layers: {},
    categories: {},
    groupOrder: null,
    settings3D: { map3D: false, buildings3D: false }
  };
  const parsed = readJSON(LAYER_STORAGE_KEY, null);
  if (!parsed || typeof parsed !== 'object') return defaultCfg;
  return {
    ...defaultCfg,
    ...parsed,
    layers: parsed.layers || {},
    categories: parsed.categories || {},
    groupOrder: Array.isArray(parsed.groupOrder) ? parsed.groupOrder : null,
    settings3D: { ...defaultCfg.settings3D, ...(parsed.settings3D || {}) }
  };
}

export function saveStoredConfig(config) {
  writeJSON(LAYER_STORAGE_KEY, config);
}

export function notifyConfigChanged() {
  events.emit(EVENTS.LAYER_CONFIG_CHANGED, getStoredConfig());
}

function getUserGroupOrderKey() {
  const user = getCurrentUser();
  const profileId = getActiveProfileId();
  const userId = user?.user_id || user?.username || '';
  if (userId || profileId) {
    return `nnaper_layer_groups_order_${userId || 'anon'}${profileId ? `_${profileId}` : ''}`;
  }
  return 'nnaper_layer_groups_order';
}

export function getCustomGroupOrder() {
  const scoped = readJSON(getUserGroupOrderKey(), null);
  if (Array.isArray(scoped) && scoped.length > 0) return scoped;
  const fallback = readJSON('nnaper_layer_groups_order', null);
  if (Array.isArray(fallback) && fallback.length > 0) return fallback;
  const cfg = getStoredConfig();
  return Array.isArray(cfg.groupOrder) && cfg.groupOrder.length > 0 ? cfg.groupOrder : null;
}

export function saveCustomGroupOrder(order) {
  if (!Array.isArray(order)) return;
  writeJSON(getUserGroupOrderKey(), order);
  writeJSON('nnaper_layer_groups_order', order);
  const cfg = getStoredConfig();
  cfg.groupOrder = order;
  saveStoredConfig(cfg);
  notifyConfigChanged();
}

export function updateLayerProperty(layerId, patch) {
  const cfg = getStoredConfig();
  cfg.layers[layerId] = mergeLayerStyle(cfg.layers[layerId], layerId, patch);
  saveStoredConfig(cfg);
  notifyConfigChanged();
}

export function updateCategoryVisibility(categoryName, isVisible) {
  const cfg = getStoredConfig();
  cfg.categories[categoryName] = Boolean(isVisible);
  saveStoredConfig(cfg);
  notifyConfigChanged();
}

export function update3DSettings(patch) {
  const cfg = getStoredConfig();
  Object.assign(cfg.settings3D, patch);
  saveStoredConfig(cfg);
  notifyConfigChanged();
}

export function getRawLayer(map, layerId) {
  if (baseStyleRef && Array.isArray(baseStyleRef.layers)) {
    const found = baseStyleRef.layers.find((l) => l.id === layerId);
    if (found) return found;
  }
  const styleLayers = map?.getStyle?.()?.layers || [];
  return styleLayers.find((l) => l.id === layerId) || null;
}

export function getLayerColor(layer) {
  const p = layer?.paint || {};
  const val = p['line-color'] || p['fill-color'] || p['circle-color'] || p['fill-extrusion-color'] || p['text-color'];
  if (typeof val === 'string' && val.startsWith('#')) return val;
  if (layer?.id === 'GPS / Ślad trasy') return readString('nnaper_track_color', '#06b6d4') || '#06b6d4';
  return '#38bdf8';
}

export function getLayerStrokeColor(layer) {
  const p = layer?.paint || {};
  const val = p['circle-stroke-color'];
  if (typeof val === 'string' && val.startsWith('#')) return val;
  return '#ffffff';
}

export function ensureOutlineLayer(map, layerId) {
  if (!map || !map.getLayer(layerId)) return null;
  const outlineId = `${layerId}-outline-line`;
  if (map.getLayer(outlineId)) return outlineId;
  const raw = getRawLayer(map, layerId);
  if (!raw || (raw.type !== 'fill' && raw.type !== 'line')) return null;

  const paint = {
    'line-color': '#ffffff',
    'line-width': 0.0,
    'line-opacity': 0.0
  };
  if (raw.type === 'line') {
    let baseWidth = 2.0;
    try {
      const curW = map.getPaintProperty(layerId, 'line-width');
      if (typeof curW === 'number') baseWidth = curW;
      else if (raw.paint && typeof raw.paint['line-width'] === 'number') baseWidth = raw.paint['line-width'];
    } catch {}
    paint['line-gap-width'] = baseWidth;
  }

  const outlineDef = {
    id: outlineId,
    type: 'line',
    source: raw.source,
    layout: {
      'line-join': 'round',
      'line-cap': 'round',
      visibility: map.getLayoutProperty(layerId, 'visibility') || 'visible'
    },
    paint
  };
  if (raw['source-layer']) outlineDef['source-layer'] = raw['source-layer'];
  if (raw.filter) outlineDef.filter = raw.filter;

  try {
    map.addLayer(outlineDef, raw.type === 'line' ? layerId : undefined);
    return outlineId;
  } catch {
    return null;
  }
}

export function updateLineDashArray(map, layerId, isDashed, dashLen = 3, gapLen = 2) {
  if (!map || !map.getLayer(layerId)) return;
  try {
    if (isDashed) {
      map.setPaintProperty(layerId, 'line-dasharray', [Math.max(1, Number(dashLen) || 3), Math.max(1, Number(gapLen) || 2)]);
    } else {
      map.setPaintProperty(layerId, 'line-dasharray', null);
    }
  } catch {}
}

export function applySavedStyleToLayer(map, layerId) {
  if (!map || !layerId || !map.getLayer?.(layerId)) return;
  const cfg = getStoredConfig();
  const saved = savedLayerStyle(cfg.layers?.[layerId], layerId);
  if (!saved) return;
  const raw = getRawLayer(map, layerId);
  if (!raw) return;

  try {
    if (saved.color) {
      if (raw.type === 'line') map.setPaintProperty(layerId, 'line-color', saved.color);
      else if (raw.type === 'fill') map.setPaintProperty(layerId, 'fill-color', saved.color);
      else if (raw.type === 'circle') map.setPaintProperty(layerId, 'circle-color', saved.color);
      else if (raw.type === 'symbol') map.setPaintProperty(layerId, 'text-color', saved.color);
    }
    if (saved.opacity !== undefined) {
      const op = Number(saved.opacity);
      if (Number.isFinite(op)) {
        if (raw.type === 'line') map.setPaintProperty(layerId, 'line-opacity', op);
        else if (raw.type === 'fill') map.setPaintProperty(layerId, 'fill-opacity', op);
        else if (raw.type === 'circle') map.setPaintProperty(layerId, 'circle-opacity', op);
        else if (raw.type === 'symbol') {
          map.setPaintProperty(layerId, 'icon-opacity', op);
          map.setPaintProperty(layerId, 'text-opacity', op);
        } else if (raw.type === 'raster') {
          map.setPaintProperty(layerId, 'raster-opacity', op);
        }
      }
    }
    if (raw.type === 'symbol' && saved.iconSize !== undefined) {
      const sz = Number(saved.iconSize);
      if (Number.isFinite(sz)) map.setLayoutProperty(layerId, 'icon-size', sz);
    }
    if (raw.type === 'raster') {
      if (saved.rasterContrast !== undefined) map.setPaintProperty(layerId, 'raster-contrast', Number(saved.rasterContrast));
      if (saved.rasterSaturation !== undefined) map.setPaintProperty(layerId, 'raster-saturation', Number(saved.rasterSaturation));
    }
  } catch {
    // Ignore unsupported paint/layout properties on dynamic layers
  }
}

export function applyCustomizationsToMap(map) {
  if (!map) return;

  const cfg = getStoredConfig();
  let configModified = false;

  if (map.getLayer(SATELLITE_LAYER_ID)) {
    try { map.setLayoutProperty(SATELLITE_LAYER_ID, 'visibility', isVectorMode(getBasemapMode()) ? 'none' : 'visible'); } catch {}
  }

  Object.keys(cfg.layers || {}).forEach((layerId) => {
    if (layerId.includes('Zaznaczone drogi') || layerId.startsWith('osm-traversed-') || layerId.includes('outline-line')) {
      delete cfg.layers[layerId];
      configModified = true;
      return;
    }
    const saved = savedLayerStyle(cfg.layers[layerId], layerId);
    if (!saved) return;

    const layerExists = Boolean(map.getLayer(layerId));
    const outlineId = `${layerId}-outline-line`;

    if (saved.visibility !== undefined && layerId !== 'GPS / Ślad trasy' && layerId !== 'GPS / Ślad trasy / linie' && layerId !== 'Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki') {
      if (layerExists) {
        try { map.setLayoutProperty(layerId, 'visibility', saved.visibility); } catch {}
      }
      syncGlobalMirrorVisibility(map, layerId, saved.visibility);
      if (map.getLayer(outlineId)) {
        try { map.setLayoutProperty(outlineId, 'visibility', saved.visibility); } catch {}
      }
      if (layerId === 'Infrastruktura drogowa/Odcinkowe pomiary prędkości' && map.getLayer('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki')) {
        try { map.setLayoutProperty('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki', 'visibility', saved.visibility); } catch {}
      }
    }

    if (saved.color && layerExists) {
      const raw = getRawLayer(map, layerId);
      if (raw) {
        try {
          if (raw.type === 'line') map.setPaintProperty(layerId, 'line-color', saved.color);
          else if (raw.type === 'fill') map.setPaintProperty(layerId, 'fill-color', saved.color);
          else if (raw.type === 'circle') {
            if (layerId === 'GPS / Ślad trasy' && trackPaintUpdater) {
              trackPaintUpdater('circle-color', saved.color);
            } else {
              map.setPaintProperty(layerId, 'circle-color', saved.color);
            }
          } else if (raw.type === 'fill-extrusion') map.setPaintProperty(layerId, 'fill-extrusion-color', saved.color);
          else if (raw.type === 'symbol') map.setPaintProperty(layerId, 'text-color', saved.color);
        } catch {}
      }
    }

    if (saved.lineWidth !== undefined && layerExists) {
      try {
        map.setPaintProperty(layerId, 'line-width', parseFloat(saved.lineWidth));
        if (map.getLayer(outlineId)) {
          map.setPaintProperty(outlineId, 'line-gap-width', parseFloat(saved.lineWidth));
        }
      } catch {}
    }

    if (saved.isDashed !== undefined && layerExists) {
      updateLineDashArray(map, layerId, saved.isDashed, saved.dashLen || 3, saved.gapLen || 2);
    }

    if (saved.outlineWidth !== undefined || saved.outlineColor || saved.outlineIsDashed !== undefined) {
      const createdOutlineId = ensureOutlineLayer(map, layerId);
      if (createdOutlineId && map.getLayer(createdOutlineId)) {
        try {
          if (saved.outlineColor) map.setPaintProperty(createdOutlineId, 'line-color', saved.outlineColor);
          if (saved.outlineWidth !== undefined) {
            const oWidth = parseFloat(saved.outlineWidth) || 0;
            map.setPaintProperty(createdOutlineId, 'line-width', oWidth);
            map.setPaintProperty(createdOutlineId, 'line-opacity', oWidth > 0 ? 1.0 : 0.0);
          }
          if (saved.outlineIsDashed !== undefined) {
            updateLineDashArray(map, createdOutlineId, saved.outlineIsDashed, saved.outlineDashLen || 3, saved.outlineGapLen || 2);
          }
        } catch {}
      }
    }

    if (saved.circleRadius !== undefined && layerExists) {
      const raw = getRawLayer(map, layerId);
      if (!raw || raw.type === 'circle') {
        try {
          const r = parseFloat(saved.circleRadius);
          if (layerId === 'GPS / Ślad trasy' && trackPaintUpdater) trackPaintUpdater('circle-radius', r);
          else map.setPaintProperty(layerId, 'circle-radius', r);
        } catch {}
      }
    }

    if (saved.strokeColor && layerExists) {
      try {
        if (layerId === 'GPS / Ślad trasy' && trackPaintUpdater) trackPaintUpdater('circle-stroke-color', saved.strokeColor);
        else map.setPaintProperty(layerId, 'circle-stroke-color', saved.strokeColor);
      } catch {}
    }

    if (saved.strokeWidth !== undefined && layerExists) {
      try {
        const sw = parseFloat(saved.strokeWidth);
        if (layerId === 'GPS / Ślad trasy' && trackPaintUpdater) trackPaintUpdater('circle-stroke-width', sw);
        else map.setPaintProperty(layerId, 'circle-stroke-width', sw);
      } catch {}
    }

    if (saved.textSize !== undefined && layerExists) {
      const tsVal = parseFloat(saved.textSize);
      try { map.setLayoutProperty(layerId, 'text-size', tsVal); } catch {}
      const mirrorId = GLOBAL_LAYER_MIRROR[layerId];
      if (mirrorId && map.getLayer(mirrorId)) {
        try { map.setLayoutProperty(mirrorId, 'text-size', tsVal); } catch {}
      }
    }

    if (saved.opacity !== undefined && layerExists) {
      const raw = getRawLayer(map, layerId);
      if (raw) {
        try {
          const opVal = parseFloat(saved.opacity);
          if (raw.type === 'fill') map.setPaintProperty(layerId, 'fill-opacity', opVal);
          else if (raw.type === 'line') map.setPaintProperty(layerId, 'line-opacity', opVal);
          else if (raw.type === 'circle') map.setPaintProperty(layerId, 'circle-opacity', opVal);
          else if (raw.type === 'symbol') {
            try { map.setPaintProperty(layerId, 'icon-opacity', opVal); } catch {}
            try { map.setPaintProperty(layerId, 'text-opacity', opVal); } catch {}
          } else if (raw.type === 'fill-extrusion') map.setPaintProperty(layerId, 'fill-extrusion-opacity', opVal);
          else if (raw.type === 'raster') map.setPaintProperty(layerId, 'raster-opacity', opVal);
        } catch {}
      }
    }

    if (saved.haloColor && layerExists) {
      try { map.setPaintProperty(layerId, 'text-halo-color', saved.haloColor); } catch {}
      const mirrorId = GLOBAL_LAYER_MIRROR[layerId];
      if (mirrorId && map.getLayer(mirrorId)) {
        try { map.setPaintProperty(mirrorId, 'text-halo-color', saved.haloColor); } catch {}
      }
    }
    if (saved.haloWidth !== undefined && layerExists) {
      const hwVal = parseFloat(saved.haloWidth);
      try { map.setPaintProperty(layerId, 'text-halo-width', hwVal); } catch {}
      const mirrorId = GLOBAL_LAYER_MIRROR[layerId];
      if (mirrorId && map.getLayer(mirrorId)) {
        try { map.setPaintProperty(mirrorId, 'text-halo-width', hwVal); } catch {}
      }
    }
  });

  const is3DBld = Boolean(cfg.settings3D?.buildings3D);
  if (map.getLayer(BUILDINGS_3D_LAYER_ID)) {
    try {
      const targetVis = is3DBld && !hasCityBuildings() ? 'visible' : 'none';
      if (map.getLayoutProperty(BUILDINGS_3D_LAYER_ID, 'visibility') !== targetVis) {
        map.setLayoutProperty(BUILDINGS_3D_LAYER_ID, 'visibility', targetVis);
      }
    } catch {}
  }

  const is3DMap = Boolean(cfg.settings3D?.map3D);
  try {
    if (is3DMap) {
      map.setTerrain({ source: 'terrain-dem', exaggeration: 0.85 });
    } else if (typeof map.getTerrain === 'function' && map.getTerrain()) {
      map.setTerrain(null);
    }
  } catch {}

  if (configModified) saveStoredConfig(cfg);
}

export function applyPresetById(map, presetId) {
  const preset = getAllPresets().find((p) => p.preset_id === presetId);
  if (!preset || !preset.config) return false;

  writeString('nnaper_active_preset_id', presetId);

  const styleLayers = (baseStyleRef && Array.isArray(baseStyleRef.layers))
    ? baseStyleRef.layers
    : (map?.getStyle?.()?.layers || []);

  if (map && styleLayers.length > 0) {
    styleLayers.forEach((raw) => {
      if (!map.getLayer(raw.id)) return;
      const baseVis = raw.layout?.visibility || 'visible';
      try { map.setLayoutProperty(raw.id, 'visibility', baseVis); } catch {}
      if (raw.paint) {
        Object.keys(raw.paint).forEach((k) => {
          try { map.setPaintProperty(raw.id, k, raw.paint[k]); } catch {}
        });
      }
      if (raw.type === 'line' && (!raw.paint || !raw.paint['line-dasharray'])) {
        try { map.setPaintProperty(raw.id, 'line-dasharray', null); } catch {}
      }
      const outlineId = `${raw.id}-outline-line`;
      if (map.getLayer(outlineId)) {
        try {
          map.setPaintProperty(outlineId, 'line-width', 0.0);
          map.setPaintProperty(outlineId, 'line-opacity', 0.0);
        } catch {}
      }
    });
  }

  const newCfg = JSON.parse(JSON.stringify(preset.config));
  saveStoredConfig(newCfg);
  applyCustomizationsToMap(map);
  sync3DButtonsUI();
  notifyConfigChanged();
  return true;
}

export function set3DMap(map, enabled, resetPitch = false) {
  const isEnabled = Boolean(enabled);
  update3DSettings({ map3D: isEnabled });
  try {
    if (isEnabled) {
      map.setTerrain({ source: 'terrain-dem', exaggeration: 0.85 });
      if (resetPitch && map.getPitch() < 15) map.easeTo({ pitch: 45, duration: 600 });
    } else {
      if (typeof map.getTerrain === 'function' && map.getTerrain()) map.setTerrain(null);
      if (resetPitch && map.getPitch() > 0) map.easeTo({ pitch: 0, duration: 600 });
    }
  } catch (err) {
    console.warn('Błąd zmiany trybu terenu 3D:', err);
  }
  sync3DButtonsUI();
}

export function set3DBuildings(map, enabled) {
  const isEnabled = Boolean(enabled);
  update3DSettings({ buildings3D: isEnabled });
  if (map.getLayer(BUILDINGS_3D_LAYER_ID)) {
    try { map.setLayoutProperty(BUILDINGS_3D_LAYER_ID, 'visibility', isEnabled && !hasCityBuildings() ? 'visible' : 'none'); } catch {}
  }
  sync3DButtonsUI();
}

export function sync3DButtonsUI() {
  const cfg = getStoredConfig();
  const map3D = Boolean(cfg.settings3D?.map3D);
  const bld3D = Boolean(cfg.settings3D?.buildings3D);

  document.querySelectorAll('#btn-toggle-3d-map').forEach((btn) => {
    btn.classList.toggle('active', map3D);
    btn.setAttribute('aria-pressed', map3D ? 'true' : 'false');
  });
  document.querySelectorAll('#btn-toggle-3d-buildings').forEach((btn) => {
    btn.classList.toggle('active', bld3D);
    btn.setAttribute('aria-pressed', bld3D ? 'true' : 'false');
  });
}

export function setup3DControls(map, { resetPitchOnMap3D = true } = {}) {
  sync3DButtonsUI();
  document.querySelectorAll('#btn-toggle-3d-map').forEach((btn) => {
    btn.onclick = () => set3DMap(map, !getStoredConfig().settings3D?.map3D, resetPitchOnMap3D);
  });
  document.querySelectorAll('#btn-toggle-3d-buildings').forEach((btn) => {
    btn.onclick = () => set3DBuildings(map, !getStoredConfig().settings3D?.buildings3D);
  });
  map.on('styledata', () => {
    const isEnabled = Boolean(getStoredConfig().settings3D?.buildings3D);
    try {
      if (map.getLayer(BUILDINGS_3D_LAYER_ID)) {
        const targetVis = isEnabled && !hasCityBuildings() ? 'visible' : 'none';
        if (map.getLayoutProperty(BUILDINGS_3D_LAYER_ID, 'visibility') !== targetVis) {
          map.setLayoutProperty(BUILDINGS_3D_LAYER_ID, 'visibility', targetVis);
        }
      }
    } catch {}
  });
}

export function resetAllCustomizations() {
  removeKey(LAYER_STORAGE_KEY);
  removeKey('nnaper_track_color');
  window.location.reload();
}
