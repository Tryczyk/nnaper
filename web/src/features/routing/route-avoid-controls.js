import { bindVerticalItemDrag } from '../../core/drag-drop.js';
import { readJSON, writeJSON } from '../../core/storage.js';
import { getActiveProfileId, getCurrentUser } from '../auth/session.js';

export const AVERSION_SLIDERS_CONFIG = [
  { rngId: 'rng-av-traversed', prefKey: 'aversion_traversed', boolKey: 'avoid_traversed' },
  { rngId: 'rng-av-highways', prefKey: 'aversion_highways', boolKey: 'avoid_highways' },
  { rngId: 'rng-av-slow', prefKey: 'aversion_below_speed', boolKey: 'avoid_below_speed' },
  { rngId: 'rng-av-fast', prefKey: 'aversion_above_speed', boolKey: 'avoid_above_speed' },
  { rngId: 'rng-av-bumps', prefKey: 'aversion_speed_bumps' },
  { rngId: 'rng-av-signals', prefKey: 'aversion_traffic_signals' },
  { rngId: 'rng-av-inter', prefKey: 'aversion_intersections' },
  { rngId: 'rng-av-cross', prefKey: 'aversion_crossings' },
  { rngId: 'rng-av-round', prefKey: 'aversion_roundabouts' }
];

export function createRouteAvoidControls({
  map,
  routePlannerPanel,
  routePlannerStats,
  routePlannerHint,
  locateUserOnMap,
  routePreferences,
  autoRouteConfig,
  getAvoidPoints,
  setAvoidPoints,
  renderAvoidZones,
  scheduleCalculation,
  setStartFromCoords,
  onGenerateAutoRoute
}) {
  let pickingAvoidPointOnMap = false;

  function getUserAvoidanceSettingsKey() {
    const user = getCurrentUser();
    const profileId = getActiveProfileId();
    const userId = user?.user_id || user?.username || '';
    if (userId || profileId) return `nnaper_route_avoidance_settings_${userId || 'anon'}${profileId ? `_${profileId}` : ''}`;
    return 'nnaper_route_avoidance_settings';
  }

  function saveUserAvoidanceSettings() {
    const list = document.querySelector('.route-clean-sliders-list');
    if (!list) return;
    const rows = Array.from(list.querySelectorAll('.route-compact-slider-row'));
    const order = rows.map((r) => r.dataset.avoidId).filter(Boolean);
    const checked = {};
    rows.forEach((r) => {
      const chk = r.querySelector('.route-avoid-checkbox');
      if (r.dataset.avoidId && chk) checked[r.dataset.avoidId] = chk.checked;
    });
    const inpMin = list.querySelector('#inp-av-min-speed');
    const inpMax = list.querySelector('#inp-av-max-speed');
    const settings = {
      order,
      checked,
      avoid_below_speed_kmh: inpMin ? parseInt(inpMin.value, 10) || 50 : 50,
      avoid_above_speed_kmh: inpMax ? parseInt(inpMax.value, 10) || 90 : 90
    };
    writeJSON(getUserAvoidanceSettingsKey(), settings);
    writeJSON('nnaper_route_avoidance_settings', settings);
  }

  function updateAvoidancePreferencesFromUI(shouldRecalculate = true) {
    const list = document.querySelector('.route-clean-sliders-list');
    if (!list) return;
    const rows = Array.from(list.querySelectorAll('.route-compact-slider-row'));
    let rankWeight = 9;
    rows.forEach((row) => {
      const avoidId = row.dataset.avoidId;
      const isChecked = Boolean(row.querySelector('.route-avoid-checkbox')?.checked);
      const cfg = AVERSION_SLIDERS_CONFIG.find((c) => c.rngId === avoidId);
      if (!cfg) return;
      row.classList.toggle('is-active', isChecked);
      if (isChecked) {
        routePreferences[cfg.prefKey] = rankWeight;
        if (cfg.boolKey) routePreferences[cfg.boolKey] = true;
        rankWeight = Math.max(1, rankWeight - 1);
      } else {
        routePreferences[cfg.prefKey] = 0;
        if (cfg.boolKey) routePreferences[cfg.boolKey] = false;
      }
    });
    saveUserAvoidanceSettings();
    if (shouldRecalculate) scheduleCalculation();
  }

  function syncAvoidanceFromStorage() {
    const list = document.querySelector('.route-clean-sliders-list');
    if (!list) return;
    const settings = readJSON(getUserAvoidanceSettingsKey(), null) || readJSON('nnaper_route_avoidance_settings', null);
    if (settings && Array.isArray(settings.order)) {
      const rowMap = new Map(Array.from(list.querySelectorAll('.route-compact-slider-row')).map((r) => [r.dataset.avoidId, r]));
      settings.order.forEach((id) => {
        const r = rowMap.get(id);
        if (r) { list.appendChild(r); rowMap.delete(id); }
      });
      rowMap.forEach((r) => list.appendChild(r));
    }
    if (settings?.checked) {
      list.querySelectorAll('.route-compact-slider-row').forEach((r) => {
        const id = r.dataset.avoidId;
        const chk = r.querySelector('.route-avoid-checkbox');
        if (chk && id && settings.checked[id] !== undefined) {
          chk.checked = Boolean(settings.checked[id]);
          r.classList.toggle('is-active', chk.checked);
        }
      });
    }
    if (settings?.avoid_below_speed_kmh) {
      const inpMin = list.querySelector('#inp-av-min-speed');
      if (inpMin) inpMin.value = String(settings.avoid_below_speed_kmh);
      routePreferences.avoid_below_speed_kmh = settings.avoid_below_speed_kmh;
    }
    if (settings?.avoid_above_speed_kmh) {
      const inpMax = list.querySelector('#inp-av-max-speed');
      if (inpMax) inpMax.value = String(settings.avoid_above_speed_kmh);
      routePreferences.avoid_above_speed_kmh = settings.avoid_above_speed_kmh;
    }
    updateAvoidancePreferencesFromUI(false);
  }

  function renderAvoidPointsUI() {
    const sec = document.getElementById('route-avoid-section');
    const listEl = document.getElementById('route-avoid-list');
    if (!sec || !listEl) return;
    const pts = getAvoidPoints();
    if (!pts.length) {
      sec.style.display = 'none';
      listEl.innerHTML = '';
      return;
    }
    sec.style.display = 'block';
    listEl.innerHTML = '';
    pts.forEach((ap, idx) => {
      const row = document.createElement('div');
      row.className = 'route-avoid-item-row';
      row.innerHTML = `
        <button type="button" class="btn-route-avoid-jump" title="Pokaż punkt na mapie">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><circle cx="12" cy="12" r="10"/><line x1="22" y1="12" x2="18" y2="12"/><line x1="6" y1="12" x2="2" y2="12"/><line x1="12" y1="6" x2="12" y2="2"/><line x1="12" y1="22" x2="12" y2="18"/></svg>
          <span>Punkt #${idx + 1}</span>
        </button>
        <div class="route-avoid-item-controls">
          <input type="number" class="route-avoid-radius-input" min="50" max="5000" step="50" value="${ap.radius_m || 300}" title="Promień unikania (m)" />
          <span class="route-avoid-unit">m</span>
          <button type="button" class="btn-route-avoid-del" title="Usuń punkt unikania" aria-label="Usuń punkt unikania">&times;</button>
        </div>
      `;
      row.querySelector('.btn-route-avoid-jump')?.addEventListener('click', () => {
        map.flyTo({ center: [ap.lon, ap.lat], zoom: Math.max(map.getZoom(), 15), duration: 700 });
      });
      row.querySelector('.route-avoid-radius-input')?.addEventListener('change', (e) => {
        ap.radius_m = Math.max(50, parseFloat(e.target.value) || 300);
        renderAvoidZones();
        scheduleCalculation();
      });
      row.querySelector('.btn-route-avoid-del')?.addEventListener('click', () => {
        const next = getAvoidPoints().slice();
        next.splice(idx, 1);
        setAvoidPoints(next);
        renderAvoidZones();
        renderAvoidPointsUI();
        scheduleCalculation();
      });
      listEl.appendChild(row);
    });
  }

  function addAvoidPoint(lon, lat, radiusM = 300) {
    const next = getAvoidPoints().slice();
    next.push({ lon: Number(lon), lat: Number(lat), radius_m: Number(radiusM) || 300 });
    setAvoidPoints(next);
    renderAvoidZones();
    renderAvoidPointsUI();
    scheduleCalculation();
  }

  function setupAdvancedRouteControlsUI() {
    if (!routePlannerPanel || document.getElementById('route-advanced-controls-box')) return;
    const box = document.createElement('div');
    box.id = 'route-advanced-controls-box';
    box.className = 'route-controls-clean-panel';

    const dragIcon = '<svg width="12" height="12" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="8" cy="5" r="2"/><circle cx="16" cy="5" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="8" cy="19" r="2"/><circle cx="16" cy="19" r="2"/></svg>';
    const rowsHtml = [
      ['rng-av-traversed', 'chk-av-traversed', '<label for="chk-av-traversed" class="route-compact-slider-label">Przebyte już drogi</label>'],
      ['rng-av-highways', 'chk-av-highways', '<label for="chk-av-highways" class="route-compact-slider-label">Autostrady i ekspresówki</label>'],
      ['rng-av-slow', 'chk-av-slow', '<div class="route-compact-slider-label route-slider-label-speed"><span>Drogi &lt;</span><input type="number" id="inp-av-min-speed" class="route-inline-speed-input" min="10" max="140" step="5" value="50" /><span>km/h</span></div>'],
      ['rng-av-fast', 'chk-av-fast', '<div class="route-compact-slider-label route-slider-label-speed"><span>Drogi &gt;</span><input type="number" id="inp-av-max-speed" class="route-inline-speed-input" min="10" max="140" step="5" value="90" /><span>km/h</span></div>'],
      ['rng-av-bumps', 'chk-av-bumps', '<label for="chk-av-bumps" class="route-compact-slider-label">Progi zwalniające</label>'],
      ['rng-av-signals', 'chk-av-signals', '<label for="chk-av-signals" class="route-compact-slider-label">Sygnalizacja świetlna</label>'],
      ['rng-av-inter', 'chk-av-inter', '<label for="chk-av-inter" class="route-compact-slider-label">Skrzyżowania</label>'],
      ['rng-av-cross', 'chk-av-cross', '<label for="chk-av-cross" class="route-compact-slider-label">Przejścia dla pieszych</label>'],
      ['rng-av-round', 'chk-av-round', '<label for="chk-av-round" class="route-compact-slider-label">Ronda</label>']
    ].map(([id, chkId, html]) => `<div class="route-compact-slider-row" data-avoid-id="${id}"><button type="button" class="route-drag-handle route-avoid-drag-handle" title="Przeciągnij, aby zmienić priorytet" aria-label="Zmień priorytet">${dragIcon}</button><input type="checkbox" id="${chkId}" class="route-avoid-checkbox" />${html}</div>`).join('');

    box.innerHTML = `<div class="route-quick-actions-row"><button type="button" id="btn-route-use-my-loc" class="route-clean-btn route-clean-btn-blue">Moja lokalizacja</button><button type="button" id="btn-route-pick-avoid" class="route-clean-btn route-clean-btn-red">+ Punkt unikania</button></div><div id="route-avoid-section" class="route-clean-section" style="display:none;"><div class="route-avoid-header"><span class="route-clean-section-title route-avoid-title">Punkty unikania</span></div><div id="route-avoid-list" class="route-avoid-list"></div></div><div class="route-discovery-mode-box"><label class="route-clean-subtoggle"><input type="checkbox" id="chk-route-prefer-unvisited" /><span>Odkrywaj nowe drogi (Discovery Route)</span></label><div class="route-discovery-bias-row" id="route-discovery-bias-row" hidden><span>Waga odkrycia:</span><input type="range" id="rng-route-discovery-bias" min="0.1" max="1" step="0.05" value="0.5" /><strong id="val-route-discovery-bias">50%</strong></div></div><details id="route-prefs-details" class="route-advanced-box route-clean-details" open><summary class="route-clean-summary">Wagi unikania przeszkód i dróg (0–9)</summary><div class="route-clean-sliders-list">${rowsHtml}</div></details><div class="route-clean-section" id="route-recreation-generator-section"><div class="route-recreation-head"><span class="route-recreation-title">Generator trasy rekreacyjnej</span><input type="checkbox" id="chk-route-auto-mode" checked hidden /></div><div id="route-auto-params" class="route-auto-params"><div class="route-auto-grid"><label class="route-clean-metric-field"><span>Długość km</span><input type="number" id="inp-route-target-km" min="1" max="500" step="1" value="25" class="route-clean-num-input" /></label><label class="route-clean-metric-field"><span>Czas min</span><input type="number" id="inp-route-target-min" min="1" max="600" step="1" value="35" class="route-clean-num-input" /></label></div><label class="route-clean-subtoggle"><input type="checkbox" id="chk-route-auto-loop" checked /><span>Pętla powrotna do startu</span></label><button type="button" id="btn-route-generate-auto" class="route-clean-primary-btn"><svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><polygon points="5 3 19 12 5 21 5 3"></polygon></svg><span>Generuj</span></button></div></div>`;

    const listSec = routePlannerPanel.querySelector('.route-list-section');
    if (listSec?.parentNode) listSec.parentNode.insertBefore(box, listSec.nextSibling);
    else routePlannerPanel.insertBefore(box, routePlannerStats);

    box.querySelector('#btn-route-use-my-loc')?.addEventListener('click', () => {
      locateUserOnMap?.((coords) => {
        if (!coords) return;
        const lon = coords.lon ?? coords.longitude;
        const lat = coords.lat ?? coords.latitude;
        if (typeof lon === 'number' && typeof lat === 'number') setStartFromCoords(lon, lat, 'Moja lokalizacja');
      });
    });

    const btnPickAvoid = box.querySelector('#btn-route-pick-avoid');
    btnPickAvoid?.addEventListener('click', () => {
      pickingAvoidPointOnMap = !pickingAvoidPointOnMap;
      btnPickAvoid.classList.toggle('active', pickingAvoidPointOnMap);
      btnPickAvoid.textContent = pickingAvoidPointOnMap ? 'Kliknij na mapie...' : '+ Punkt unikania';
      if (routePlannerHint) {
        routePlannerHint.textContent = pickingAvoidPointOnMap
          ? 'Kliknij lewym przyciskiem na mapie, aby postawić punkt unikania.'
          : 'Punkt unikania można też dodać prawym przyciskiem myszy.';
      }
    });

    map.on('click', (e) => {
      if (!pickingAvoidPointOnMap) return;
      pickingAvoidPointOnMap = false;
      btnPickAvoid?.classList.remove('active');
      if (btnPickAvoid) btnPickAvoid.textContent = '+ Punkt unikania';
      addAvoidPoint(e.lngLat.lng, e.lngLat.lat, 300);
    });

    const inpKm = box.querySelector('#inp-route-target-km');
    const inpMin = box.querySelector('#inp-route-target-min');
    const chkLoop = box.querySelector('#chk-route-auto-loop');
    const btnGenAuto = box.querySelector('#btn-route-generate-auto');

    inpKm?.addEventListener('input', () => { autoRouteConfig.target_km = parseFloat(inpKm.value) || 0; });
    inpMin?.addEventListener('input', () => { autoRouteConfig.target_minutes = parseFloat(inpMin.value) || 0; });
    chkLoop?.addEventListener('change', () => { autoRouteConfig.return_to_start = chkLoop.checked; });

    btnGenAuto?.addEventListener('click', async () => {
      const km = parseFloat(inpKm?.value || '0') || 0;
      const min = parseFloat(inpMin?.value || '0') || 0;
      if (km <= 0 && min <= 0) {
        if (routePlannerStats) routePlannerStats.textContent = 'Podaj długość (km) lub czas (min) trasy rekreacyjnej.';
        return;
      }
      autoRouteConfig.enabled = true;
      autoRouteConfig.target_km = km;
      autoRouteConfig.target_minutes = min;
      autoRouteConfig.return_to_start = Boolean(chkLoop?.checked);

      const originalHtml = btnGenAuto.innerHTML;
      btnGenAuto.disabled = true;
      btnGenAuto.textContent = 'Generowanie...';
      try {
        await onGenerateAutoRoute();
      } finally {
        btnGenAuto.disabled = false;
        btnGenAuto.innerHTML = originalHtml;
      }
    });

    const commitSpeed = (inputEl, prefKey, aversionKey, avoidKey, val) => {
      const clamped = Math.max(10, Math.min(140, val));
      inputEl.value = String(clamped);
      routePreferences[prefKey] = clamped;
      saveUserAvoidanceSettings();
      if (routePreferences[aversionKey] > 0 || routePreferences[avoidKey]) scheduleCalculation();
    };
    const bindSpeedInput = (inputEl, prefKey, aversionKey, avoidKey, defVal) => {
      if (!inputEl) return;
      inputEl.value = String(routePreferences[prefKey] || defVal);
      inputEl.addEventListener('click', (e) => e.stopPropagation());
      inputEl.addEventListener('keydown', (e) => e.stopPropagation());
      const onCommit = () => commitSpeed(inputEl, prefKey, aversionKey, avoidKey, parseInt(inputEl.value, 10) || defVal);
      inputEl.addEventListener('change', onCommit);
      inputEl.addEventListener('blur', onCommit);
      inputEl.addEventListener('wheel', (e) => {
        e.preventDefault();
        e.stopPropagation();
        commitSpeed(inputEl, prefKey, aversionKey, avoidKey, (parseInt(inputEl.value, 10) || defVal) + (e.deltaY < 0 ? 5 : -5));
      }, { passive: false });
    };

    bindSpeedInput(box.querySelector('#inp-av-min-speed'), 'avoid_below_speed_kmh', 'aversion_below_speed', 'avoid_below_speed', 50);
    bindSpeedInput(box.querySelector('#inp-av-max-speed'), 'avoid_above_speed_kmh', 'aversion_above_speed', 'avoid_above_speed', 90);

    const chkPreferUnvisited = box.querySelector('#chk-route-prefer-unvisited');
    const rngBias = box.querySelector('#rng-route-discovery-bias');
    const biasRow = box.querySelector('#route-discovery-bias-row');
    const biasValEl = box.querySelector('#val-route-discovery-bias');
    const syncDiscoveryControls = () => {
      if (chkPreferUnvisited) chkPreferUnvisited.checked = Boolean(routePreferences.prefer_unvisited);
      if (biasRow) biasRow.hidden = !routePreferences.prefer_unvisited;
      const bias = Number(routePreferences.discovery_bias) || 0.5;
      if (rngBias) rngBias.value = String(bias);
      if (biasValEl) biasValEl.textContent = `${Math.round(bias * 100)}%`;
    };
    syncDiscoveryControls();
    chkPreferUnvisited?.addEventListener('change', () => {
      routePreferences.prefer_unvisited = Boolean(chkPreferUnvisited.checked);
      if (biasRow) biasRow.hidden = !routePreferences.prefer_unvisited;
      scheduleCalculation();
    });
    rngBias?.addEventListener('input', () => {
      const bias = Math.max(0.1, Math.min(1, parseFloat(rngBias.value) || 0.5));
      routePreferences.discovery_bias = bias;
      if (biasValEl) biasValEl.textContent = `${Math.round(bias * 100)}%`;
    });
    rngBias?.addEventListener('change', () => scheduleCalculation());

    const listContainer = box.querySelector('.route-clean-sliders-list');
    if (listContainer) {
      listContainer.querySelectorAll('.route-compact-slider-row').forEach((row) => {
        const handle = row.querySelector('.route-avoid-drag-handle');
        row.querySelector('.route-avoid-checkbox')?.addEventListener('change', () => updateAvoidancePreferencesFromUI(true));
        if (handle) {
          bindVerticalItemDrag({
            container: listContainer,
            item: row,
            handle,
            itemSelector: '.route-compact-slider-row',
            handleSelector: '.route-avoid-drag-handle',
            scrollContainerSelector: '.route-planner-scroll-body',
            ghostClass: 'route-point-ghost route-compact-slider-row-ghost',
            indicatorClass: 'route-drop-indicator route-avoid-drop-indicator',
            prepareGhost: (orig, ghost) => {
              const oc = orig.querySelector('input[type="checkbox"]');
              const gc = ghost.querySelector('input[type="checkbox"]');
              if (oc && gc) gc.checked = oc.checked;
              const on = orig.querySelector('input[type="number"]');
              const gn = ghost.querySelector('input[type="number"]');
              if (on && gn) gn.value = on.value;
            },
            onReorder: (fromIdx, toIdx) => {
              const rows = Array.from(listContainer.querySelectorAll('.route-compact-slider-row'));
              const moving = rows[fromIdx];
              if (!moving) return;
              if (toIdx >= rows.length - 1) listContainer.appendChild(moving);
              else if (toIdx > fromIdx) listContainer.insertBefore(moving, rows[toIdx + 1]);
              else listContainer.insertBefore(moving, rows[toIdx]);
              updateAvoidancePreferencesFromUI(true);
            }
          });
        }
      });
      syncAvoidanceFromStorage();
    }
  }

  function applySavedPreferences(prefs, avoidPoints) {
    const list = document.querySelector('.route-clean-sliders-list');
    if (prefs && typeof prefs === 'object') {
      AVERSION_SLIDERS_CONFIG.forEach((cfg) => {
        if (prefs[cfg.prefKey] !== undefined) routePreferences[cfg.prefKey] = Number(prefs[cfg.prefKey]) || 0;
        if (cfg.boolKey && prefs[cfg.boolKey] !== undefined) routePreferences[cfg.boolKey] = Boolean(prefs[cfg.boolKey]);
      });
      if (prefs.avoid_below_speed_kmh !== undefined) routePreferences.avoid_below_speed_kmh = Number(prefs.avoid_below_speed_kmh) || 50;
      if (prefs.avoid_above_speed_kmh !== undefined) routePreferences.avoid_above_speed_kmh = Number(prefs.avoid_above_speed_kmh) || 90;
      if (prefs.prefer_unvisited !== undefined) routePreferences.prefer_unvisited = Boolean(prefs.prefer_unvisited);
      if (prefs.discovery_bias !== undefined) routePreferences.discovery_bias = Number(prefs.discovery_bias) || 0.5;
      const chkPU = document.getElementById('chk-route-prefer-unvisited');
      const rngB = document.getElementById('rng-route-discovery-bias');
      const bRow = document.getElementById('route-discovery-bias-row');
      const bVal = document.getElementById('val-route-discovery-bias');
      if (chkPU) chkPU.checked = Boolean(routePreferences.prefer_unvisited);
      if (bRow) bRow.hidden = !routePreferences.prefer_unvisited;
      if (rngB) rngB.value = String(routePreferences.discovery_bias || 0.5);
      if (bVal) bVal.textContent = `${Math.round((Number(routePreferences.discovery_bias) || 0.5) * 100)}%`;
      if (list) {
        list.querySelectorAll('.route-compact-slider-row').forEach((row) => {
          const cfg = AVERSION_SLIDERS_CONFIG.find((c) => c.rngId === row.dataset.avoidId);
          const chk = row.querySelector('.route-avoid-checkbox');
          if (cfg && chk) {
            const active = Boolean((cfg.boolKey && routePreferences[cfg.boolKey]) || routePreferences[cfg.prefKey] > 0);
            chk.checked = active;
            row.classList.toggle('is-active', active);
          }
        });
        const inpMin = list.querySelector('#inp-av-min-speed');
        const inpMax = list.querySelector('#inp-av-max-speed');
        if (inpMin) inpMin.value = String(routePreferences.avoid_below_speed_kmh || 50);
        if (inpMax) inpMax.value = String(routePreferences.avoid_above_speed_kmh || 90);
      }
    }
    const cleanAvoid = Array.isArray(avoidPoints)
      ? avoidPoints.map((a) => ({ lon: Number(a.lon), lat: Number(a.lat), radius_m: Number(a.radius_m) || 300 }))
      : [];
    setAvoidPoints(cleanAvoid);
    renderAvoidZones();
    renderAvoidPointsUI();
  }

  return {
    setupAdvancedRouteControlsUI,
    renderAvoidPointsUI,
    addAvoidPoint,
    syncAvoidanceFromStorage,
    applySavedPreferences,
    resetPickingState: () => { pickingAvoidPointOnMap = false; }
  };
}
