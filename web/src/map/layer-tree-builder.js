import { bindVerticalItemDrag } from '../core/drag-drop.js';
import { events, EVENTS } from '../core/events.js';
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
    const container = document.getElementById(containerId);
    if (!container) return;
    const savedOrder = getCustomGroupOrder();
    if (!savedOrder || !savedOrder.length) return;
    const nodes = Array.from(container.children).filter((el) => el.classList.contains('tree-node'));
    const nodeMap = new Map();
    nodes.forEach((n) => {
      if (n.dataset.groupName) nodeMap.set(n.dataset.groupName, n);
    });
    savedOrder.forEach((name) => {
      const n = nodeMap.get(name);
      if (n) {
        container.appendChild(n);
        nodeMap.delete(name);
      }
    });
    nodeMap.forEach((n) => container.appendChild(n));
  }

  function syncTreeUI(containerId = 'tree-container') {
    const container = document.getElementById(containerId);
    if (!container) return;
    const cfg = getStoredConfig();
    container.querySelectorAll('.leaf-container').forEach((leafBox) => {
      const lid = leafBox.dataset.layerId;
      if (!lid || lid === 'GPS / Ślad trasy') return;
      const cb = leafBox.querySelector('.leaf-left input[type="checkbox"]');
      if (!cb) return;
      const saved = cfg.layers[lid];
      if (saved && saved.visibility !== undefined) {
        cb.checked = saved.visibility === 'visible';
      } else if (map.getLayer(lid)) {
        cb.checked = map.getLayoutProperty(lid, 'visibility') !== 'none';
      }
    });
  }

  function buildLayerTree(containerId = 'tree-container') {
    const container = document.getElementById(containerId);
    if (!container) return;
    container.innerHTML = '';

    const cfg = getStoredConfig();
    const layers = map.getStyle()?.layers || [];
    const groups = {};
    layers.forEach((layer) => {
      if (shouldSkipLayer(layer.id)) return;
      const parts = layer.id.split('/').map((p) => p.trim());
      const groupName = parts.length > 1 ? parts[0] : 'Inne';
      const leafTitle = parts.length > 1 ? parts[1] : layer.id.trim();
      if (!groups[groupName]) groups[groupName] = [];
      groups[groupName].push({ id: layer.id, title: leafTitle });
    });

    const sortDefault = (a, b) => {
      const prio = (n) => (n.trim() === 'GPS' ? 1 : 10);
      const pa = prio(a);
      const pb = prio(b);
      return pa !== pb ? pa - pb : a.localeCompare(b, 'pl');
    };

    const savedOrder = getCustomGroupOrder();
    const allGroupNames = Object.keys(groups);
    const sortedGroupNames = savedOrder && savedOrder.length > 0
      ? [...savedOrder.filter((n) => allGroupNames.includes(n)), ...allGroupNames.filter((n) => !savedOrder.includes(n)).sort(sortDefault)]
      : allGroupNames.sort(sortDefault);

    sortedGroupNames.forEach((groupName) => {
      const childList = groups[groupName];
      const node = document.createElement('div');
      node.className = 'tree-node';
      node.dataset.groupName = groupName;

      const header = document.createElement('div');
      header.className = 'node-header';
      const label = document.createElement('div');
      label.className = 'node-label';

      const dragHandle = document.createElement('button');
      dragHandle.type = 'button';
      dragHandle.className = 'route-drag-handle layer-group-drag-handle';
      dragHandle.setAttribute('aria-label', `Zmień kolejność grupy ${groupName}`);
      dragHandle.title = 'Przeciągnij, aby zmienić kolejność grupy (lub użyj strzałek góra/dół)';
      dragHandle.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="8" cy="5" r="2"/><circle cx="16" cy="5" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="8" cy="19" r="2"/><circle cx="16" cy="19" r="2"/></svg>';
      dragHandle.addEventListener('click', (e) => e.stopPropagation());

      const pCheckbox = document.createElement('input');
      pCheckbox.type = 'checkbox';
      const isGpsGroup = groupName.trim() === 'GPS';
      let initialCatChecked = !isGpsGroup;
      if (cfg.categories && cfg.categories[groupName] !== undefined) {
        initialCatChecked = Boolean(cfg.categories[groupName]);
      }
      pCheckbox.checked = initialCatChecked;
      pCheckbox.addEventListener('click', (e) => e.stopPropagation());

      const pTitle = document.createElement('span');
      pTitle.textContent = isGpsGroup ? 'Ślady GPS' : groupName;
      label.append(dragHandle, pCheckbox, pTitle);

      const arrow = document.createElement('span');
      arrow.className = isGpsGroup ? 'arrow' : 'arrow collapsed';
      arrow.innerHTML = '&#9660;';
      header.append(label, arrow);

      const childrenBox = document.createElement('div');
      childrenBox.className = isGpsGroup ? 'node-children' : 'node-children collapsed';

      const toggleCollapse = () => {
        childrenBox.classList.toggle('collapsed');
        arrow.classList.toggle('collapsed');
      };
      header.addEventListener('click', (e) => {
        if (e.target === pCheckbox || e.target.closest('.layer-group-drag-handle, input, select')) return;
        toggleCollapse();
      });
      arrow.addEventListener('click', (e) => {
        e.stopPropagation();
        toggleCollapse();
      });

      const childInputs = [];
      childList.forEach((child) => {
        const saved = cfg.layers[child.id] || {};
        const leafBox = document.createElement('div');
        leafBox.className = 'leaf-container';
        leafBox.dataset.layerId = child.id;

        if (child.id === 'GPS / Ślad trasy') {
          const timeSection = document.createElement('div');
          timeSection.className = 'time-filter-section';
          const replayBtn = document.createElement('button');
          replayBtn.type = 'button';
          replayBtn.id = 'btn-open-playback';
          replayBtn.className = 'menu-action-btn btn-trigger-playback gps-replay-btn';
          replayBtn.title = 'Uruchom odtwarzacz telemetryczny (Replay trasy)';
          replayBtn.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><polygon points="5 3 19 12 5 21 5 3"></polygon></svg><span>Replay trasy</span>';
          replayBtn.addEventListener('click', (e) => {
            e.preventDefault();
            e.stopPropagation();
            events.emit(document.body.classList.contains('playback-mode') ? EVENTS.PLAYBACK_CLOSE : EVENTS.PLAYBACK_OPEN);
          });
          const timeTitle = document.createElement('span');
          timeTitle.className = 'time-filter-title';
          timeTitle.textContent = 'FILTR CZASU:';
          const timeTreeHolder = document.createElement('div');
          timeTreeHolder.innerHTML = '<em class="time-tree-msg">Ładowanie dat...</em>';
          timeSection.append(replayBtn, timeTitle, timeTreeHolder);
          leafBox.appendChild(timeSection);
          timeFilter.buildInlineTimeFilter(timeTreeHolder);
        } else {
          const leaf = document.createElement('div');
          leaf.className = 'leaf-item';
          const leftDiv = document.createElement('div');
          leftDiv.className = 'leaf-left';
          const cCheckbox = document.createElement('input');
          cCheckbox.type = 'checkbox';
          const layerDefaultVisible = map.getLayer(child.id)
            ? map.getLayoutProperty(child.id, 'visibility') !== 'none'
            : initialCatChecked;
          cCheckbox.checked = saved.visibility !== undefined ? saved.visibility === 'visible' : layerDefaultVisible;
          childInputs.push(cCheckbox);

          const cTitle = document.createElement('span');
          cTitle.className = 'layer-title-text';
          cTitle.textContent = child.title;
          cTitle.title = child.id;
          cTitle.addEventListener('click', (e) => {
            e.stopPropagation();
            cCheckbox.checked = !cCheckbox.checked;
            cCheckbox.dispatchEvent(new Event('change'));
          });
          leftDiv.append(cCheckbox, cTitle);
          leaf.appendChild(leftDiv);
          leafBox.appendChild(leaf);

          cCheckbox.addEventListener('change', () => {
            applyLayerVisibility(map, child.id, cCheckbox.checked ? 'visible' : 'none');
            const checkedCount = childInputs.filter((i) => i.checked).length;
            pCheckbox.checked = checkedCount === childInputs.length;
            pCheckbox.indeterminate = checkedCount > 0 && checkedCount < childInputs.length;
            updateCategoryVisibility(groupName, pCheckbox.checked);

            if (getCurrentStudioLayerId?.() === child.id) {
              const studioVisChk = document.getElementById('studio-layer-vis-chk');
              if (studioVisChk) studioVisChk.checked = cCheckbox.checked;
            }
          });
        }
        childrenBox.appendChild(leafBox);
      });

      if (isGpsGroup) {
        timeFilter.bindGpsMasterCheckbox(pCheckbox);
      } else if (childInputs.length > 0) {
        const checkedCount = childInputs.filter((i) => i.checked).length;
        pCheckbox.checked = checkedCount === childInputs.length;
        pCheckbox.indeterminate = checkedCount > 0 && checkedCount < childInputs.length;
        pCheckbox.addEventListener('change', () => {
          const isChecked = pCheckbox.checked;
          pCheckbox.indeterminate = false;
          updateCategoryVisibility(groupName, isChecked);
          const vis = isChecked ? 'visible' : 'none';
          childInputs.forEach((ci, idx) => {
            ci.checked = isChecked;
            applyLayerVisibility(map, childList[idx].id, vis);
          });
        });
      }

      node.append(header, childrenBox);
      container.appendChild(node);

      bindVerticalItemDrag({
        container,
        item: node,
        handle: dragHandle,
        itemSelector: ':scope > .tree-node',
        handleSelector: '.layer-group-drag-handle',
        scrollContainerSelector: '.menu-body',
        ghostClass: 'route-point-ghost layer-group-ghost',
        indicatorClass: 'route-drop-indicator layer-group-drop-indicator',
        prepareGhost: (_orig, ghost) => {
          const children = ghost.querySelector('.node-children');
          if (children) children.remove();
        },
        onReorder: (from, to) => reorderLayerGroups(from, to, container)
      });
    });

    if (typeof onStudioOpen === 'function') {
      // Reserved post-build hook
    }
  }

  return { syncGroupOrderUI, syncTreeUI, buildLayerTree };
}
