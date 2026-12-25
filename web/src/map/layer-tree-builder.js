import { createElement } from 'react';
import { renderInto } from '../core/react-root.jsx';
import { LayerTreeTab } from '../features/panel/LayerTreeTab.jsx';
import {
  getCustomGroupOrder,
  getStoredConfig,
  saveCustomGroupOrder,
  syncGlobalMirrorVisibility,
  updateCategoryVisibility,
  updateLayerProperty
} from './layer-config.js';

const SPEED_SECTION_ID = 'Infrastruktura drogowa/Odcinkowe pomiary prędkości';
const SPEED_SIGNS_ID = 'Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki';

function shouldSkipLayer(id) {
  return (
    id === 'bg' ||
    id.startsWith('base-') ||
    id.endsWith('-outline-line') ||
    id === SPEED_SIGNS_ID ||
    id.startsWith('sat-') ||
    id.startsWith('playback-') ||
    id.startsWith('GPS / Ślad trasy / ') ||
    id.startsWith('osm-traversed-') ||
    id.startsWith('global-') ||
    id.startsWith('Budynki') ||
    id.startsWith('Podkłady') ||
    id.startsWith('nnaper-') ||
    id.startsWith('inline-') ||
    id.startsWith('user-location-') ||
    id.startsWith('discovery-') ||
    (id.startsWith('GPS / ') && id !== 'GPS / Ślad trasy') ||
    id === 'GPS'
  );
}

function applyLayerVisibility(map, layerId, vis) {
  if (map.getLayer(layerId)) map.setLayoutProperty(layerId, 'visibility', vis);
  syncGlobalMirrorVisibility(map, layerId, vis);
  if (map.getLayer(`${layerId}-outline-line`)) {
    map.setLayoutProperty(`${layerId}-outline-line`, 'visibility', vis);
  }
  if (layerId === SPEED_SECTION_ID && map.getLayer(SPEED_SIGNS_ID)) {
    map.setLayoutProperty(SPEED_SIGNS_ID, 'visibility', vis);
    updateLayerProperty(SPEED_SIGNS_ID, { visibility: vis });
  }
  updateLayerProperty(layerId, { visibility: vis });
}

export function createTreeBuilder({ map, getCurrentStudioLayerId, onStudioOpen, timeFilter }) {
  function reorderLayerGroups(fromIndex, toIndex, container) {
    if (!container) container = document.getElementById('tree-container');
    if (!container) return;
    const nodes = Array.from(container.children).filter((el) => el.classList.contains('tree-node'));
    if (fromIndex === toIndex || fromIndex < 0 || toIndex < 0 || fromIndex >= nodes.length || toIndex >= nodes.length) return;
    const moving = nodes[fromIndex];
    if (toIndex >= nodes.length - 1) container.appendChild(moving);
    else if (toIndex > fromIndex) container.insertBefore(moving, nodes[toIndex + 1]);
    else container.insertBefore(moving, nodes[toIndex]);

    const newOrder = Array.from(container.children)
      .filter((el) => el.classList.contains('tree-node') && el.dataset.groupName)
      .map((el) => el.dataset.groupName);
    saveCustomGroupOrder(newOrder);
  }

  function syncGroupOrderUI(containerId = 'tree-container') {
    buildLayerTree(containerId);
  }

  function syncTreeUI(containerId = 'tree-container') {
    buildLayerTree(containerId);
  }

  function buildLayerTree(containerId = 'tree-container') {
    const container = document.getElementById(containerId);
    if (!container) return;

    const layers = map.getStyle()?.layers || [];
    const layerItems = layers
      .filter((layer) => !shouldSkipLayer(layer.id))
      .map((layer) => ({ id: layer.id }));

    const isLayerChecked = (layerId) => {
      const cfg = getStoredConfig();
      const saved = cfg.layers[layerId];
      if (saved && saved.visibility !== undefined) {
        return saved.visibility === 'visible';
      }
      if (map.getLayer(layerId)) {
        return map.getLayoutProperty(layerId, 'visibility') !== 'none';
      }
      return true;
    };

    renderInto(
      container,
      createElement(LayerTreeTab, {
        map,
        layerItems,
        groupOrder: getCustomGroupOrder() || [],
        isLayerChecked,
        onToggleLayer: (layerId, checked) => {
          applyLayerVisibility(map, layerId, checked ? 'visible' : 'none');
        },
        onToggleBranch: (branch, leafIds, checked) => {
          const vis = checked ? 'visible' : 'none';
          leafIds.forEach((lid) => applyLayerVisibility(map, lid, vis));
          if (branch.depth === 1) {
            updateCategoryVisibility(branch.label, checked);
          }
        },
        onStyleLeaf: (layerId) => {
          if (typeof onStudioOpen === 'function') onStudioOpen(layerId);
        }
      })
    );
  }

  return {
    buildLayerTree,
    syncTreeUI,
    syncGroupOrderUI,
    reorderLayerGroups,
    getCurrentStudioLayerId,
    timeFilter
  };
}
