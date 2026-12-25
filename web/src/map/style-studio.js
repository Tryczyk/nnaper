import { createElement } from 'react';
import { escapeHtml } from '../core/dom.js';
import { renderInto } from '../core/react-root.jsx';
import { StyleStudioTab } from '../features/panel/StyleStudioTab.jsx';
import { resetLayerStyle, savedLayerStyle } from './basemap-state.js';
import {
  ensureOutlineLayer,
  getLayerColor,
  getLayerStrokeColor,
  getRawLayer,
  getStoredConfig,
  GLOBAL_LAYER_MIRROR,
  notifyConfigChanged,
  saveStoredConfig,
  updateLayerProperty,
  updateLineDashArray
} from './layer-config.js';

const PRESET_COLORS = [
  '#ef4444', '#f97316', '#f59e0b', '#eab308', '#84cc16', '#22c55e',
  '#10b981', '#06b6d4', '#0ea5e9', '#38bdf8', '#3b82f6', '#6366f1',
  '#8b5cf6', '#a855f7', '#d946ef', '#ec4899', '#f43f5e', '#ffffff',
  '#cbd5e1', '#94a3b8', '#475569', '#1e293b', '#0f172a', '#020617'
];

const TYPE_LABELS = {
  fill: 'Wypełnienie (Obszar)',
  line: 'Linia / Droga',
  circle: 'Punkty / Markery',
  symbol: 'Etykiety / Ikony',
  'fill-extrusion': 'Bryły 3D',
  raster: 'Podkład rastrowy'
};

function isExcludedLayerId(lid) {
  return (
    !lid ||
    lid === 'bg' ||
    lid.startsWith('base-') ||
    lid.endsWith('-outline-line') ||
    lid.endsWith('-casing') ||
    lid.endsWith('-focus') ||
    lid === 'Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki' ||
    lid.startsWith('sat-') ||
    lid.startsWith('playback-') ||
    lid.startsWith('GPS / Ślad trasy / ') ||
    lid.startsWith('osm-traversed-') ||
    lid.startsWith('Budynki') ||
    lid.startsWith('Podkłady') ||
    lid.startsWith('inline-') ||
    lid.startsWith('user-location-') ||
    lid.startsWith('discovery-') ||
    (lid.startsWith('GPS / ') && lid !== 'GPS / Ślad trasy') ||
    lid === 'GPS'
  );
}

export function createStyleStudioController(map, { updateTrackPaintProperty, syncTreeUI } = {}) {
  let currentLayerId = null;
  let isPipetteActive = false;

  const isOpen = () => {
    const panel = document.getElementById('style-studio-panel');
    return Boolean(panel && panel.style.display !== 'none');
  };

  function setPipetteMode(active) {
    isPipetteActive = Boolean(active);
    const btn = document.getElementById('btn-studio-pipette');
    const indicator = document.getElementById('pipette-active-indicator');
    if (btn) btn.classList.toggle('active', isPipetteActive);
    if (indicator) indicator.textContent = isPipetteActive ? 'Aktywny' : 'Wyłączony';
    if (map?.getCanvas?.()) {
      map.getCanvas().style.cursor = isPipetteActive ? 'crosshair' : '';
    }
  }

  function highlightActivePresetChip(containerId, color) {
    const container = document.getElementById(containerId);
    if (!container || !color) return;
    const target = color.toLowerCase();
    container.querySelectorAll('.studio-color-chip').forEach((chip) => {
      chip.classList.toggle('active', (chip.dataset.color || '').toLowerCase() === target);
    });
  }

  function renderPresetChips(containerId, onSelectColor) {
    const container = document.getElementById(containerId);
    if (!container) return;
    container.innerHTML = '';
    PRESET_COLORS.forEach((col) => {
      const chip = document.createElement('button');
      chip.type = 'button';
      chip.className = 'studio-color-chip';
      chip.dataset.color = col;
      chip.style.backgroundColor = col;
      chip.title = col.toUpperCase();
      chip.setAttribute('aria-label', `Kolor ${col}`);
      chip.addEventListener('click', () => onSelectColor(col));
      container.appendChild(chip);
    });
  }

  function populateLayerSelect() {
    const select = document.getElementById('studio-layer-select');
    if (!select || !map) return;
    const layers = map.getStyle()?.layers || [];
    const groups = {};
    layers.forEach((l) => {
      if (isExcludedLayerId(l.id)) return;
      const parts = l.id.split('/').map((p) => p.trim());
      const gName = parts.length > 1 ? parts[0] : 'Inne';
      const title = parts.length > 1 ? parts[1] : l.id;
      if (!groups[gName]) groups[gName] = [];
      groups[gName].push({ id: l.id, title });
    });

    select.innerHTML = '';
    Object.keys(groups).sort((a, b) => a.localeCompare(b, 'pl')).forEach((gName) => {
      const og = document.createElement('optgroup');
      og.label = gName === 'GPS' ? 'Ślady GPS' : gName;
      groups[gName].forEach((item) => {
        const opt = document.createElement('option');
        opt.value = item.id;
        opt.textContent = item.title;
        og.appendChild(opt);
      });
      select.appendChild(og);
    });
  }

  function updateLiveColor(col) {
    if (!currentLayerId || !map) return;
    const picker = document.getElementById('studio-main-color-picker');
    const hex = document.getElementById('studio-main-color-hex');
    if (picker) picker.value = col;
    if (hex) hex.value = col.toUpperCase();
    highlightActivePresetChip('studio-preset-chips', col);

    const raw = getRawLayer(map, currentLayerId);
    if (raw && map.getLayer(currentLayerId)) {
      try {
        if (raw.type === 'line') map.setPaintProperty(currentLayerId, 'line-color', col);
        else if (raw.type === 'fill') map.setPaintProperty(currentLayerId, 'fill-color', col);
        else if (raw.type === 'circle') {
          if (currentLayerId === 'GPS / Ślad trasy') updateTrackPaintProperty?.('circle-color', col);
          else map.setPaintProperty(currentLayerId, 'circle-color', col);
        } else if (raw.type === 'fill-extrusion') map.setPaintProperty(currentLayerId, 'fill-extrusion-color', col);
        else if (raw.type === 'symbol') map.setPaintProperty(currentLayerId, 'text-color', col);
      } catch {}
    }
    updateLayerProperty(currentLayerId, { color: col });
  }

  function updateLiveOpacity(pctVal) {
    if (!currentLayerId || !map) return;
    const op = Math.max(0, Math.min(1, Number(pctVal) / 100));
    const badge = document.getElementById('studio-opacity-val');
    if (badge) badge.textContent = `${Math.round(op * 100)}%`;

    const raw = getRawLayer(map, currentLayerId);
    if (raw && map.getLayer(currentLayerId)) {
      try {
        if (raw.type === 'fill') map.setPaintProperty(currentLayerId, 'fill-opacity', op);
        else if (raw.type === 'line') map.setPaintProperty(currentLayerId, 'line-opacity', op);
        else if (raw.type === 'circle') map.setPaintProperty(currentLayerId, 'circle-opacity', op);
        else if (raw.type === 'symbol') {
          try { map.setPaintProperty(currentLayerId, 'icon-opacity', op); } catch {}
          try { map.setPaintProperty(currentLayerId, 'text-opacity', op); } catch {}
        } else if (raw.type === 'fill-extrusion') map.setPaintProperty(currentLayerId, 'fill-extrusion-opacity', op);
      } catch {}
    }
    updateLayerProperty(currentLayerId, { opacity: op });
  }

  function updateLiveLineWidth(val) {
    if (!currentLayerId || !map) return;
    const w = parseFloat(val) || 1.5;
    const badge = document.getElementById('studio-line-width-val');
    if (badge) badge.textContent = `${w.toFixed(1)} px`;
    if (map.getLayer(currentLayerId)) {
      try { map.setPaintProperty(currentLayerId, 'line-width', w); } catch {}
    }
    const outlineId = `${currentLayerId}-outline-line`;
    if (map.getLayer(outlineId)) {
      try { map.setPaintProperty(outlineId, 'line-gap-width', w); } catch {}
    }
    updateLayerProperty(currentLayerId, { lineWidth: w });
  }

  function updateLiveLineDash() {
    if (!currentLayerId || !map) return;
    const chk = document.getElementById('studio-line-dash-chk');
    const params = document.getElementById('studio-line-dash-params');
    const lenSlider = document.getElementById('studio-dash-len-slider');
    const gapSlider = document.getElementById('studio-dash-gap-slider');
    const lenBadge = document.getElementById('studio-dash-len-val');
    const gapBadge = document.getElementById('studio-dash-gap-val');

    const isDashed = Boolean(chk?.checked);
    const dashLen = parseInt(lenSlider?.value || '3', 10);
    const gapLen = parseInt(gapSlider?.value || '2', 10);
    if (params) params.style.display = isDashed ? 'block' : 'none';
    if (lenBadge) lenBadge.textContent = `${dashLen} px`;
    if (gapBadge) gapBadge.textContent = `${gapLen} px`;

    updateLineDashArray(map, currentLayerId, isDashed, dashLen, gapLen);
    updateLayerProperty(currentLayerId, { isDashed, dashLen, gapLen });
  }

  function updateLiveOutline() {
    if (!currentLayerId || !map) return;
    const chk = document.getElementById('studio-outline-chk');
    const wrapColor = document.getElementById('wrap-outline-color');
    const params = document.getElementById('studio-outline-params');
    const picker = document.getElementById('studio-outline-color-picker');
    const widthSlider = document.getElementById('studio-outline-width-slider');
    const widthBadge = document.getElementById('studio-outline-width-val');
    const dashChk = document.getElementById('studio-outline-dash-chk');
    const dashParams = document.getElementById('studio-outline-dash-params');
    const dashLenSlider = document.getElementById('studio-outline-dash-len-slider');
    const dashGapSlider = document.getElementById('studio-outline-dash-gap-slider');
    const dashLenBadge = document.getElementById('studio-outline-dash-len-val');
    const dashGapBadge = document.getElementById('studio-outline-dash-gap-val');

    const enabled = Boolean(chk?.checked);
    const color = picker?.value || '#ffffff';
    const width = enabled ? parseFloat(widthSlider?.value || '1.5') : 0;
    const isDashed = Boolean(dashChk?.checked);
    const dashLen = parseInt(dashLenSlider?.value || '3', 10);
    const gapLen = parseInt(dashGapSlider?.value || '2', 10);

    if (wrapColor) wrapColor.style.display = enabled ? 'flex' : 'none';
    if (params) params.style.display = enabled ? 'block' : 'none';
    if (widthBadge) widthBadge.textContent = `${parseFloat(widthSlider?.value || '1.5').toFixed(1)} px`;
    if (dashParams) dashParams.style.display = isDashed ? 'block' : 'none';
    if (dashLenBadge) dashLenBadge.textContent = `${dashLen} px`;
    if (dashGapBadge) dashGapBadge.textContent = `${gapLen} px`;

    const outlineId = ensureOutlineLayer(map, currentLayerId);
    if (outlineId && map.getLayer(outlineId)) {
      try {
        map.setPaintProperty(outlineId, 'line-color', color);
        map.setPaintProperty(outlineId, 'line-width', width);
        map.setPaintProperty(outlineId, 'line-opacity', enabled && width > 0 ? 1.0 : 0.0);
        updateLineDashArray(map, outlineId, isDashed, dashLen, gapLen);
      } catch {}
    }

    updateLayerProperty(currentLayerId, {
      outlineColor: color,
      outlineWidth: width,
      outlineIsDashed: isDashed,
      outlineDashLen: dashLen,
      outlineGapLen: gapLen
    });
  }

  function updateLiveCircle() {
    if (!currentLayerId || !map) return;
    const rSlider = document.getElementById('studio-circle-radius-slider');
    const rBadge = document.getElementById('studio-circle-radius-val');
    const swSlider = document.getElementById('studio-circle-stroke-width-slider');
    const swBadge = document.getElementById('studio-circle-stroke-width-val');
    const scPicker = document.getElementById('studio-circle-stroke-color-picker');

    const r = parseFloat(rSlider?.value || '4.5');
    const sw = parseFloat(swSlider?.value || '0');
    const sc = scPicker?.value || '#ffffff';
    if (rBadge) rBadge.textContent = `${r.toFixed(1)} px`;
    if (swBadge) swBadge.textContent = `${sw.toFixed(1)} px`;

    if (currentLayerId === 'GPS / Ślad trasy') {
      updateTrackPaintProperty?.('circle-radius', r);
      updateTrackPaintProperty?.('circle-stroke-width', sw);
      updateTrackPaintProperty?.('circle-stroke-color', sc);
    } else if (map.getLayer(currentLayerId)) {
      try {
        map.setPaintProperty(currentLayerId, 'circle-radius', r);
        map.setPaintProperty(currentLayerId, 'circle-stroke-width', sw);
        map.setPaintProperty(currentLayerId, 'circle-stroke-color', sc);
      } catch {}
    }
    updateLayerProperty(currentLayerId, { circleRadius: r, strokeWidth: sw, strokeColor: sc });
  }

  function updateLiveSymbol() {
    if (!currentLayerId || !map) return;
    const tsSlider = document.getElementById('studio-text-size-slider');
    const tsBadge = document.getElementById('studio-text-size-val');
    const hwSlider = document.getElementById('studio-text-halo-slider');
    const hwBadge = document.getElementById('studio-text-halo-val');
    const hcPicker = document.getElementById('studio-text-halo-color-picker');

    const ts = parseFloat(tsSlider?.value || '12');
    const hw = parseFloat(hwSlider?.value || '1.5');
    const hc = hcPicker?.value || '#0f172a';
    if (tsBadge) tsBadge.textContent = `${ts} px`;
    if (hwBadge) hwBadge.textContent = `${hw.toFixed(1)} px`;

    if (map.getLayer(currentLayerId)) {
      try {
        map.setLayoutProperty(currentLayerId, 'text-size', ts);
        map.setPaintProperty(currentLayerId, 'text-halo-width', hw);
        map.setPaintProperty(currentLayerId, 'text-halo-color', hc);
      } catch {}
    }
    const mirrorId = GLOBAL_LAYER_MIRROR[currentLayerId];
    if (mirrorId && map.getLayer(mirrorId)) {
      try {
        map.setLayoutProperty(mirrorId, 'text-size', ts);
        map.setPaintProperty(mirrorId, 'text-halo-width', hw);
        map.setPaintProperty(mirrorId, 'text-halo-color', hc);
      } catch {}
    }
    updateLayerProperty(currentLayerId, { textSize: ts, haloWidth: hw, haloColor: hc });
  }

  function loadLayerIntoStudio(layerId) {
    if (!map || !layerId) return;
    currentLayerId = layerId;

    const raw = getRawLayer(map, layerId) || { id: layerId, type: 'line', paint: {}, layout: {} };
    const cfg = getStoredConfig();
    const saved = savedLayerStyle(cfg.layers[layerId], layerId) || {};
    const lType = raw.type || 'line';

    const select = document.getElementById('studio-layer-select');
    if (select && select.value !== layerId) select.value = layerId;

    const typeBadge = document.getElementById('studio-layer-type-badge');
    if (typeBadge) typeBadge.textContent = TYPE_LABELS[lType] || lType;

    const displayName = document.getElementById('studio-layer-display-name');
    if (displayName) displayName.textContent = layerId;

    const visChk = document.getElementById('studio-layer-vis-chk');
    if (visChk) {
      const curVis = map.getLayer(layerId) ? map.getLayoutProperty(layerId, 'visibility') : 'visible';
      visChk.checked = curVis !== 'none';
    }

    const show = (id, visible) => {
      const el = document.getElementById(id);
      if (el) el.style.display = visible ? 'block' : 'none';
    };

    const isIconOnlySymbol = lType === 'symbol' && raw.layout?.['icon-image'] && !raw.layout?.['text-field'];
    show('group-main-color', !isIconOnlySymbol);
    show('group-opacity', true);
    show('group-line-width', lType === 'line');
    show('group-line-dash', lType === 'line');
    show('group-outline', lType === 'line' || lType === 'fill');
    show('group-circle', lType === 'circle');
    show('group-symbol', lType === 'symbol' && !isIconOnlySymbol);

    const color = saved.color || getLayerColor(raw);
    const mainPicker = document.getElementById('studio-main-color-picker');
    const mainHex = document.getElementById('studio-main-color-hex');
    if (mainPicker) mainPicker.value = color;
    if (mainHex) mainHex.value = color.toUpperCase();
    highlightActivePresetChip('studio-preset-chips', color);

    const opacity = saved.opacity !== undefined ? Number(saved.opacity) : 1.0;
    const opSlider = document.getElementById('studio-opacity-slider');
    const opVal = document.getElementById('studio-opacity-val');
    if (opSlider) opSlider.value = String(Math.round(opacity * 100));
    if (opVal) opVal.textContent = `${Math.round(opacity * 100)}%`;

    if (lType === 'line') {
      const lw = saved.lineWidth !== undefined ? Number(saved.lineWidth) : (typeof raw.paint?.['line-width'] === 'number' ? raw.paint['line-width'] : 2.0);
      const lwSlider = document.getElementById('studio-line-width-slider');
      const lwVal = document.getElementById('studio-line-width-val');
      if (lwSlider) lwSlider.value = String(lw);
      if (lwVal) lwVal.textContent = `${lw.toFixed(1)} px`;

      const isDashed = saved.isDashed !== undefined ? Boolean(saved.isDashed) : Array.isArray(raw.paint?.['line-dasharray']);
      const dashChk = document.getElementById('studio-line-dash-chk');
      const dashParams = document.getElementById('studio-line-dash-params');
      const dashLen = saved.dashLen || 3;
      const gapLen = saved.gapLen || 2;
      if (dashChk) dashChk.checked = isDashed;
      if (dashParams) dashParams.style.display = isDashed ? 'block' : 'none';
      const lenSlider = document.getElementById('studio-dash-len-slider');
      const gapSlider = document.getElementById('studio-dash-gap-slider');
      const lenBadge = document.getElementById('studio-dash-len-val');
      const gapBadge = document.getElementById('studio-dash-gap-val');
      if (lenSlider) lenSlider.value = String(dashLen);
      if (gapSlider) gapSlider.value = String(gapLen);
      if (lenBadge) lenBadge.textContent = `${dashLen} px`;
      if (gapBadge) gapBadge.textContent = `${gapLen} px`;
    }

    if (lType === 'line' || lType === 'fill') {
      const hasOutline = Number(saved.outlineWidth || 0) > 0;
      const outChk = document.getElementById('studio-outline-chk');
      const wrapOutColor = document.getElementById('wrap-outline-color');
      const outParams = document.getElementById('studio-outline-params');
      const outPicker = document.getElementById('studio-outline-color-picker');
      const outHex = document.getElementById('studio-outline-color-hex');
      const outWidth = document.getElementById('studio-outline-width-slider');
      const outWidthVal = document.getElementById('studio-outline-width-val');
      const outCol = saved.outlineColor || '#ffffff';
      const outW = hasOutline ? Number(saved.outlineWidth) : 1.5;

      if (outChk) outChk.checked = hasOutline;
      if (wrapOutColor) wrapOutColor.style.display = hasOutline ? 'flex' : 'none';
      if (outParams) outParams.style.display = hasOutline ? 'block' : 'none';
      if (outPicker) outPicker.value = outCol;
      if (outHex) outHex.value = outCol.toUpperCase();
      if (outWidth) outWidth.value = String(outW);
      if (outWidthVal) outWidthVal.textContent = `${outW.toFixed(1)} px`;
      highlightActivePresetChip('studio-outline-preset-chips', outCol);
    }

    if (lType === 'circle') {
      const r = saved.circleRadius !== undefined ? Number(saved.circleRadius) : (typeof raw.paint?.['circle-radius'] === 'number' ? raw.paint['circle-radius'] : 4.5);
      const sw = saved.strokeWidth !== undefined ? Number(saved.strokeWidth) : (typeof raw.paint?.['circle-stroke-width'] === 'number' ? raw.paint['circle-stroke-width'] : 0);
      const sc = saved.strokeColor || getLayerStrokeColor(raw);
      const rSlider = document.getElementById('studio-circle-radius-slider');
      const rVal = document.getElementById('studio-circle-radius-val');
      const swSlider = document.getElementById('studio-circle-stroke-width-slider');
      const swVal = document.getElementById('studio-circle-stroke-width-val');
      const scPicker = document.getElementById('studio-circle-stroke-color-picker');
      if (rSlider) rSlider.value = String(r);
      if (rVal) rVal.textContent = `${r.toFixed(1)} px`;
      if (swSlider) swSlider.value = String(sw);
      if (swVal) swVal.textContent = `${sw.toFixed(1)} px`;
      if (scPicker) scPicker.value = sc;
    }

    if (lType === 'symbol' && !isIconOnlySymbol) {
      const rawTs = raw.layout?.['text-size'];
      const defaultTs = typeof rawTs === 'number'
        ? rawTs
        : (layerId.includes('Miasta') ? 18.5 : layerId.includes('Miejscowości') ? 15 : 13.5);
      const ts = saved.textSize !== undefined ? Number(saved.textSize) : defaultTs;
      const hw = saved.haloWidth !== undefined ? Number(saved.haloWidth) : (Number(raw.paint?.['text-halo-width']) || 2.2);
      const hc = saved.haloColor || raw.paint?.['text-halo-color'] || '#090d16';
      const tsSlider = document.getElementById('studio-text-size-slider');
      const tsVal = document.getElementById('studio-text-size-val');
      const hwSlider = document.getElementById('studio-text-halo-slider');
      const hwVal = document.getElementById('studio-text-halo-val');
      const hcPicker = document.getElementById('studio-text-halo-color-picker');
      if (tsSlider) tsSlider.value = String(ts);
      if (tsVal) tsVal.textContent = `${ts} px`;
      if (hwSlider) hwSlider.value = String(hw);
      if (hwVal) hwVal.textContent = `${hw.toFixed(1)} px`;
      if (hcPicker) hcPicker.value = hc;
    }
  }

  function selectLayer(layerId, fromMapClick = false) {
    if (!layerId) return;
    loadLayerIntoStudio(layerId);
    if (fromMapClick) {
      const hint = document.getElementById('studio-pipette-hint');
      if (hint) {
        hint.innerHTML = `Wskazano z mapy: <strong class="studio-hint-accent">${escapeHtml(layerId)}</strong>. Dopasuj styl poniżej.`;
      }
      const metaCard = document.querySelector('.studio-layer-meta-card');
      if (metaCard) {
        metaCard.classList.add('highlight');
        setTimeout(() => metaCard.classList.remove('highlight'), 700);
      }
    }
  }

  function open(layerId) {
    const tree = document.getElementById('tree-container');
    const panel = document.getElementById('style-studio-panel');
    const menuEl = document.getElementById('menu');
    const overlays = document.getElementById('group-view-overlays');
    if (!panel) return;

    menuEl?.classList.remove('collapsed');
    if (tree) tree.style.display = 'none';
    if (overlays) overlays.style.display = 'none';
    panel.style.display = 'flex';

    populateLayerSelect();

    const select = document.getElementById('studio-layer-select');
    const target = layerId || currentLayerId || select?.options?.[0]?.value || 'Drogi/Autostrady i ekspresówki';
    selectLayer(target, false);
    setPipetteMode(false);
    let reactHost = document.getElementById('studio-react-host');
    if (!reactHost && panel) {
      reactHost = document.createElement('div');
      reactHost.id = 'studio-react-host';
      panel.appendChild(reactHost);
    }
    if (reactHost) {
      renderInto(reactHost, createElement(StyleStudioTab, { map, initialLayerId: target }));
    }
  }

  function close(andCollapse = false) {
    const tree = document.getElementById('tree-container');
    const panel = document.getElementById('style-studio-panel');
    const menuEl = document.getElementById('menu');
    const overlays = document.getElementById('group-view-overlays');
    if (panel) panel.style.display = 'none';
    if (tree) tree.style.display = 'block';
    if (overlays) overlays.style.display = '';
    setPipetteMode(false);
    if (andCollapse && menuEl) {
      menuEl.classList.add('collapsed');
      const btnToggle = document.getElementById('btn-toggle-menu');
      if (btnToggle) {
        btnToggle.setAttribute('title', 'Rozwiń wybierak warstw');
        btnToggle.setAttribute('aria-label', 'Rozwiń wybierak warstw');
      }
    }
  }

  function resetCurrentLayer() {
    if (!currentLayerId || !map) return;
    const layerId = currentLayerId;
    const raw = getRawLayer(map, layerId);
    if (!raw) return;

    if (!window.confirm(`Czy na pewno chcesz przywrócić domyślny fabryczny styl dla warstwy:\n"${layerId}"?`)) {
      return;
    }

    const cfg = getStoredConfig();
    if (cfg.layers?.[layerId]) {
      const rest = resetLayerStyle(cfg.layers[layerId], layerId);
      if (rest) cfg.layers[layerId] = rest;
      else delete cfg.layers[layerId];
      saveStoredConfig(cfg);
      notifyConfigChanged();
    }

    const lType = raw.type || 'line';
    const defColor = getLayerColor(raw);
    const outlineId = `${layerId}-outline-line`;

    try {
      if (lType === 'fill') {
        map.setPaintProperty(layerId, 'fill-color', defColor);
        map.setPaintProperty(layerId, 'fill-opacity', raw.paint?.['fill-opacity'] ?? 1.0);
      } else if (lType === 'line') {
        map.setPaintProperty(layerId, 'line-color', raw.paint?.['line-color'] ?? defColor);
        map.setPaintProperty(layerId, 'line-width', raw.paint?.['line-width'] ?? 1.5);
        map.setPaintProperty(layerId, 'line-opacity', raw.paint?.['line-opacity'] ?? 1.0);
        updateLineDashArray(map, layerId, Array.isArray(raw.paint?.['line-dasharray']), 3, 2);
      } else if (lType === 'circle') {
        if (layerId === 'GPS / Ślad trasy') {
          updateTrackPaintProperty?.('circle-color', '#06b6d4');
          updateTrackPaintProperty?.('circle-radius', 4.5);
          updateTrackPaintProperty?.('circle-stroke-width', 0);
        } else {
          map.setPaintProperty(layerId, 'circle-color', defColor);
          map.setPaintProperty(layerId, 'circle-radius', typeof raw.paint?.['circle-radius'] === 'number' ? raw.paint['circle-radius'] : 4.5);
          map.setPaintProperty(layerId, 'circle-stroke-width', 0);
        }
      } else if (lType === 'fill-extrusion') {
        map.setPaintProperty(layerId, 'fill-extrusion-color', defColor);
      } else if (lType === 'symbol') {
        map.setPaintProperty(layerId, 'text-color', defColor);
        map.setLayoutProperty(layerId, 'text-size', raw.layout?.['text-size'] ?? 13.5);
        map.setPaintProperty(layerId, 'text-halo-width', raw.paint?.['text-halo-width'] ?? 2.2);
        map.setPaintProperty(layerId, 'text-halo-color', raw.paint?.['text-halo-color'] ?? '#090d16');
        const mirrorId = GLOBAL_LAYER_MIRROR[layerId];
        if (mirrorId && map.getLayer(mirrorId)) {
          map.setPaintProperty(mirrorId, 'text-color', defColor);
          map.setLayoutProperty(mirrorId, 'text-size', raw.layout?.['text-size'] ?? 13.5);
          map.setPaintProperty(mirrorId, 'text-halo-width', raw.paint?.['text-halo-width'] ?? 2.2);
          map.setPaintProperty(mirrorId, 'text-halo-color', raw.paint?.['text-halo-color'] ?? '#090d16');
        }
      }
      if (map.getLayer(outlineId)) {
        map.setPaintProperty(outlineId, 'line-width', 0.0);
        map.setPaintProperty(outlineId, 'line-opacity', 0.0);
      }
    } catch (err) {
      console.warn('Błąd przywracania stylu:', err);
    }

    loadLayerIntoStudio(layerId);
    syncTreeUI?.();

    const hint = document.getElementById('studio-pipette-hint');
    if (hint) {
      hint.innerHTML = `Przywrócono domyślny styl dla <strong class="studio-hint-success">${escapeHtml(layerId)}</strong>.`;
    }
  }

  // Bind single listeners once
  document.getElementById('btn-close-style-studio')?.addEventListener('click', (e) => {
    e.preventDefault();
    e.stopPropagation();
    close(false);
  });
  document.getElementById('btn-studio-done')?.addEventListener('click', (e) => {
    e.preventDefault();
    e.stopPropagation();
    close(true);
  });
  document.getElementById('btn-exit-style-studio')?.addEventListener('click', (e) => {
    e.preventDefault();
    e.stopPropagation();
    close(true);
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && isOpen()) close(true);
  });

  document.getElementById('btn-studio-reset-layer')?.addEventListener('click', resetCurrentLayer);
  document.getElementById('btn-studio-pipette')?.addEventListener('click', () => setPipetteMode(!isPipetteActive));
  document.getElementById('studio-layer-select')?.addEventListener('change', (e) => selectLayer(e.target.value, false));

  document.getElementById('studio-layer-vis-chk')?.addEventListener('change', (e) => {
    if (!currentLayerId || !map) return;
    const checked = e.target.checked;
    const vis = checked ? 'visible' : 'none';
    if (map.getLayer(currentLayerId)) map.setLayoutProperty(currentLayerId, 'visibility', vis);
    if (map.getLayer(`${currentLayerId}-outline-line`)) map.setLayoutProperty(`${currentLayerId}-outline-line`, 'visibility', vis);
    updateLayerProperty(currentLayerId, { visibility: vis });

    const safeId = window.CSS && CSS.escape ? CSS.escape(currentLayerId) : currentLayerId.replace(/["\\]/g, '\\$&');
    const treeCb = document.querySelector(`.leaf-container[data-layer-id="${safeId}"] .leaf-left input[type="checkbox"]`);
    if (treeCb && treeCb.checked !== checked) {
      treeCb.checked = checked;
      treeCb.dispatchEvent(new Event('change'));
    }
  });

  renderPresetChips('studio-preset-chips', (col) => updateLiveColor(col));
  renderPresetChips('studio-outline-preset-chips', (col) => {
    const picker = document.getElementById('studio-outline-color-picker');
    const hex = document.getElementById('studio-outline-color-hex');
    if (picker) picker.value = col;
    if (hex) hex.value = col.toUpperCase();
    highlightActivePresetChip('studio-outline-preset-chips', col);
    updateLiveOutline();
  });

  document.getElementById('studio-main-color-picker')?.addEventListener('input', (e) => updateLiveColor(e.target.value));
  document.getElementById('studio-main-color-hex')?.addEventListener('input', (e) => {
    let val = e.target.value.trim();
    if (!val.startsWith('#')) val = `#${val}`;
    if (/^#[0-9A-Fa-f]{6}$/.test(val)) updateLiveColor(val);
  });
  document.getElementById('studio-opacity-slider')?.addEventListener('input', (e) => updateLiveOpacity(parseInt(e.target.value, 10)));
  document.getElementById('studio-line-width-slider')?.addEventListener('input', (e) => updateLiveLineWidth(e.target.value));
  document.getElementById('studio-line-dash-chk')?.addEventListener('change', updateLiveLineDash);
  document.getElementById('studio-dash-len-slider')?.addEventListener('input', updateLiveLineDash);
  document.getElementById('studio-dash-gap-slider')?.addEventListener('input', updateLiveLineDash);

  document.getElementById('studio-outline-chk')?.addEventListener('change', updateLiveOutline);
  document.getElementById('studio-outline-color-picker')?.addEventListener('input', (e) => {
    const hex = document.getElementById('studio-outline-color-hex');
    if (hex) hex.value = e.target.value.toUpperCase();
    highlightActivePresetChip('studio-outline-preset-chips', e.target.value);
    updateLiveOutline();
  });
  document.getElementById('studio-outline-color-hex')?.addEventListener('input', (e) => {
    let val = e.target.value.trim();
    if (!val.startsWith('#')) val = `#${val}`;
    if (/^#[0-9A-Fa-f]{6}$/.test(val)) {
      const picker = document.getElementById('studio-outline-color-picker');
      if (picker) picker.value = val;
      highlightActivePresetChip('studio-outline-preset-chips', val);
      updateLiveOutline();
    }
  });
  document.getElementById('studio-outline-width-slider')?.addEventListener('input', updateLiveOutline);
  document.getElementById('studio-outline-dash-chk')?.addEventListener('change', updateLiveOutline);
  document.getElementById('studio-outline-dash-len-slider')?.addEventListener('input', updateLiveOutline);
  document.getElementById('studio-outline-dash-gap-slider')?.addEventListener('input', updateLiveOutline);

  document.getElementById('studio-circle-radius-slider')?.addEventListener('input', updateLiveCircle);
  document.getElementById('studio-circle-stroke-width-slider')?.addEventListener('input', updateLiveCircle);
  document.getElementById('studio-circle-stroke-color-picker')?.addEventListener('input', updateLiveCircle);

  document.getElementById('studio-text-size-slider')?.addEventListener('input', updateLiveSymbol);
  document.getElementById('studio-text-halo-slider')?.addEventListener('input', updateLiveSymbol);
  document.getElementById('studio-text-halo-color-picker')?.addEventListener('input', updateLiveSymbol);

  map.on('click', (e) => {
    if (!isOpen() || !isPipetteActive) return;
    const bbox = [[e.point.x - 5, e.point.y - 5], [e.point.x + 5, e.point.y + 5]];
    const features = map.queryRenderedFeatures(bbox);
    for (const f of features || []) {
      const lid = f.layer?.id;
      if (isExcludedLayerId(lid)) continue;
      selectLayer(lid, true);
      break;
    }
  });

  map.on('mousemove', () => {
    if (isOpen() && isPipetteActive && map.getCanvas()) {
      map.getCanvas().style.cursor = 'crosshair';
    }
  });

  return {
    open,
    close,
    isOpen,
    toggle: () => (isOpen() ? close(true) : open()),
    getCurrentLayerId: () => currentLayerId
  };
}
