import { absoluteApiUrl, apiJson } from '../core/api.js';
import { bindVerticalItemDrag } from '../core/drag-drop.js';
import { events, EVENTS } from '../core/events.js';
import { MONTH_NAMES, sanitizeDatesTree } from '../core/geo.js';
import { readString, writeString } from '../core/storage.js';
import {
  getActiveProfileId,
  getActiveProfileName,
  isAuthenticated
} from '../features/auth/session.js';
import {
  applyCustomizationsToMap,
  getCustomGroupOrder,
  getStoredConfig,
  LAYER_STORAGE_KEY,
  saveCustomGroupOrder,
  setTrackPaintUpdater,
  sync3DButtonsUI,
  syncGlobalMirrorVisibility,
  updateCategoryVisibility,
  updateLayerProperty
} from './layer-config.js';
import { clearSatelliteLayers } from './satellites.js';

export function createLayerTreeController(map, { isHeatmapActive, getCurrentStudioLayerId, onStudioOpen } = {}) {
  const trackLayerIds = new Set(['GPS / Ślad trasy', 'GPS / Ślad trasy / linie']);
  const dayNodesRegistry = new Map();
  const allGpsDayCheckboxes = [];
  const allGpsYearCheckboxes = [];

  let gpsMasterCheckbox = null;
  let gpsMasterDesiredState = null;
  let trackBaseColor = readString('nnaper_track_color', '#06b6d4') || '#06b6d4';
  let trackTilesVersion = Date.now();
  let lastActiveDaysParam = null;
  let lastTrackTilesUrl = '';
  let trackTilesDebounceTimer = null;
  let trackTilesPendingForce = false;
  let updateTilesDebounceTimer = null;
  let datesTreeRequestSeq = 0;
  let datesTreeAbortCtrl = null;

  function buildTrackTilesUrl(days) {
    const params = new URLSearchParams({
      days,
      mode: 'raw',
      v: String(trackTilesVersion)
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
          'line-color': trackBaseColor,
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
          'circle-color': trackBaseColor,
          'circle-radius': 4.5,
          'circle-stroke-width': 0,
          'circle-stroke-color': trackBaseColor,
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
        map.setPaintProperty(layerId, 'line-color', trackBaseColor);
      } else {
        map.setPaintProperty(layerId, 'circle-color', trackBaseColor);
        map.setPaintProperty(layerId, 'circle-stroke-color', trackBaseColor);
      }
    });
  }

  function updateTrackPaintProperty(property, value) {
    if (property === 'circle-color' || property === 'circle-stroke-color' || property === 'line-color') {
      if (typeof value === 'string' && value.startsWith('#')) {
        trackBaseColor = value;
        writeString('nnaper_track_color', trackBaseColor);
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
    if (!gpsMasterCheckbox) return;
    const days = Array.from(dayNodesRegistry.values());
    if (days.length === 0) {
      gpsMasterCheckbox.checked = false;
      gpsMasterCheckbox.indeterminate = false;
      return;
    }
    const fullyChecked = days.filter((d) => d.dayHeader.checkbox.checked && !d.dayHeader.checkbox.indeterminate).length;
    const anyActive = days.some((d) => d.dayHeader.checkbox.checked || d.dayHeader.checkbox.indeterminate);
    gpsMasterCheckbox.checked = fullyChecked === days.length;
    gpsMasterCheckbox.indeterminate = !gpsMasterCheckbox.checked && anyActive;
  }

  function getEffectiveActiveDaysParam() {
    if (gpsMasterCheckbox && gpsMasterCheckbox.checked && !gpsMasterCheckbox.indeterminate) {
      return 'all';
    }
    if (dayNodesRegistry.size === 0) {
      return gpsMasterDesiredState === true ? 'all' : '__none__';
    }

    let hasAnyChecked = false;
    for (const dayItem of dayNodesRegistry.values()) {
      const cb = dayItem.dayHeader.checkbox;
      if (cb.checked || cb.indeterminate) {
        hasAnyChecked = true;
        break;
      }
    }
    if (!hasAnyChecked) return '__none__';

    const yearsMap = new Map();
    for (const [dateStr, dayItem] of dayNodesRegistry.entries()) {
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

    dayNodesRegistry.forEach((dayItem) => {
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
    if (updateTilesDebounceTimer) clearTimeout(updateTilesDebounceTimer);
    updateTilesDebounceTimer = setTimeout(() => {
      const nextDays = getEffectiveActiveDaysParam();
      if (nextDays !== lastActiveDaysParam) {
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
        map.setPaintProperty('GPS / Ślad trasy', 'circle-color', trackBaseColor);
        map.setPaintProperty('GPS / Ślad trasy', 'circle-stroke-color', trackBaseColor);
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
    trackTilesPendingForce = trackTilesPendingForce || force;
    clearTimeout(trackTilesDebounceTimer);
    trackTilesDebounceTimer = setTimeout(() => {
      const doForce = trackTilesPendingForce;
      trackTilesPendingForce = false;
      if (doForce) trackTilesVersion = Date.now();

      const daysParam = getEffectiveActiveDaysParam();
      const prevDays = lastActiveDaysParam;
      lastActiveDaysParam = daysParam;

      if (daysParam === '__none__') {
        if (doForce) lastTrackTilesUrl = '';
        updateTrackFilters(true);
      } else {
        const baseSrc = map.getSource('gps-track');
        const nextUrl = buildTrackTilesUrl(daysParam);
        if (baseSrc && typeof baseSrc.setTiles === 'function' && (doForce || nextUrl !== lastTrackTilesUrl)) {
          lastTrackTilesUrl = nextUrl;
          baseSrc.setTiles([nextUrl]);
        }
        updateTrackFilters(true);
      }

      if (doForce || daysParam !== prevDays) {
        events.emit(EVENTS.TRACK_FILTER_CHANGED, { days: daysParam });
      }
    }, 100);
  }

  function createFilterTreeNode(title, checked = true, collapsed = true) {
    const header = document.createElement('div');
    header.className = 'node-header time-node-header';

    const label = document.createElement('div');
    label.className = 'node-label time-node-label';

    const checkbox = document.createElement('input');
    checkbox.type = 'checkbox';
    checkbox.checked = checked;
    checkbox.addEventListener('click', (e) => e.stopPropagation());

    const text = document.createElement('span');
    text.textContent = title;

    label.appendChild(checkbox);
    label.appendChild(text);

    const arrow = document.createElement('span');
    arrow.className = collapsed ? 'arrow collapsed' : 'arrow';
    arrow.innerHTML = '&#9660;';

    header.appendChild(label);
    header.appendChild(arrow);
    return { element: header, checkbox, arrow };
  }

  function bindFilterCollapse(nodeObj, childrenBox) {
    nodeObj.element.addEventListener('click', (e) => {
      if (e.target === nodeObj.checkbox) return;
      childrenBox.classList.toggle('collapsed');
      nodeObj.arrow.classList.toggle('collapsed');
    });
  }

  function syncFilterCheckbox(parentCheckbox, childCheckboxes) {
    const checked = childCheckboxes.filter((c) => c.checked).length;
    parentCheckbox.checked = checked === childCheckboxes.length;
    parentCheckbox.indeterminate = checked > 0 && checked < childCheckboxes.length;
  }

  function syncMinuteCheckbox(minObj) {
    const checked = minObj.seconds.filter((s) => s.secCheckbox.checked).length;
    minObj.minuteHeader.checkbox.checked = checked === minObj.seconds.length;
    minObj.minuteHeader.checkbox.indeterminate = checked > 0 && checked < minObj.seconds.length;
  }

  function syncHourCheckbox(hourObj) {
    const allSecs = hourObj.minutes.flatMap((m) => m.seconds);
    const checked = allSecs.filter((s) => s.secCheckbox.checked).length;
    hourObj.hourHeader.checkbox.checked = checked === allSecs.length;
    hourObj.hourHeader.checkbox.indeterminate = checked > 0 && checked < allSecs.length;
  }

  function syncDayCheckbox(dayItem) {
    if (!dayItem.isLoaded) return;
    const allSecs = dayItem.hours.flatMap((h) => h.minutes.flatMap((m) => m.seconds));
    if (allSecs.length === 0) return;
    const checked = allSecs.filter((s) => s.secCheckbox.checked).length;
    dayItem.dayHeader.checkbox.checked = checked === allSecs.length;
    dayItem.dayHeader.checkbox.indeterminate = checked > 0 && checked < allSecs.length;
  }

  async function expandDayNode(dayItem, monthHeader, yearHeader, monthDayCheckboxes, yearDayCheckboxes) {
    if (dayItem.isLoaded || dayItem.isLoading) return;
    dayItem.isLoading = true;
    dayItem.dayChildren.innerHTML = '<div class="time-tree-msg">Ładowanie...</div>';

    try {
      const params = new URLSearchParams({ day: dayItem.dateStr });
      const profileId = getActiveProfileId();
      if (profileId) params.set('profile_id', profileId);
      const data = await apiJson(`/api/time-tree?${params.toString()}`, { method: 'GET' });
      dayItem.isLoaded = true;
      dayItem.dayChildren.innerHTML = '';

      const hours = Object.keys(data).sort((a, b) => (a === 'None' ? 1 : b === 'None' ? -1 : b.localeCompare(a)));
      if (hours.length === 0) {
        dayItem.dayChildren.innerHTML = '<div class="time-tree-msg">Brak danych czasowych.</div>';
        return;
      }

      const dayChecked = dayItem.dayHeader.checkbox.checked;
      hours.forEach((hour) => {
        const isHourNone = hour === 'None' || dayItem.dateStr === 'None';
        const hourHeader = createFilterTreeNode(isHourNone ? 'Godzina: None' : `Godzina: ${hour}:00`, dayChecked, true);
        const hourChildren = document.createElement('div');
        hourChildren.className = 'node-children collapsed time-children-indent';
        bindFilterCollapse(hourHeader, hourChildren);

        const hourObj = { hour, hourHeader, hourChildren, minutes: [] };
        dayItem.hours.push(hourObj);

        const minutes = Object.keys(data[hour]).sort((a, b) => (a === 'None' ? 1 : b === 'None' ? -1 : b.localeCompare(a)));
        minutes.forEach((minute) => {
          const isMinNone = isHourNone || minute === 'None';
          const minuteHeader = createFilterTreeNode(isMinNone ? 'Minuta: None' : `Minuta: ${hour}:${minute}`, dayChecked, true);
          const minuteChildren = document.createElement('div');
          minuteChildren.className = 'node-children collapsed time-children-indent';
          bindFilterCollapse(minuteHeader, minuteChildren);

          const minuteObj = { minute, minuteHeader, minuteChildren, seconds: [] };
          hourObj.minutes.push(minuteObj);

          const seconds = data[hour][minute].slice().sort((a, b) => (a === 'None' ? 1 : b === 'None' ? -1 : b.localeCompare(a)));
          seconds.forEach((second) => {
            const isSecNone = isMinNone || second === 'None';
            const secValue = isSecNone ? 'None' : `${dayItem.dateStr}T${hour}:${minute}:${second}`;
            const leaf = document.createElement('div');
            leaf.className = 'leaf-item time-sec-leaf';

            const secCheckbox = document.createElement('input');
            secCheckbox.type = 'checkbox';
            secCheckbox.checked = dayChecked;
            secCheckbox.value = secValue;
            secCheckbox.className = 'time-sec-checkbox';

            const secLabel = document.createElement('span');
            secLabel.textContent = isSecNone ? 'Sekunda: None' : `Sekunda: ${second}`;

            leaf.appendChild(secCheckbox);
            leaf.appendChild(secLabel);
            minuteChildren.appendChild(leaf);

            minuteObj.seconds.push({ second, secCheckbox, value: secValue });
            secCheckbox.addEventListener('change', () => {
              syncMinuteCheckbox(minuteObj);
              syncHourCheckbox(hourObj);
              syncDayCheckbox(dayItem);
              syncFilterCheckbox(monthHeader.checkbox, monthDayCheckboxes);
              syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
              syncGpsMasterCheckbox();
              updateTrackFilters();
            });
          });

          minuteHeader.checkbox.addEventListener('change', () => {
            const isChk = minuteHeader.checkbox.checked;
            minuteHeader.checkbox.indeterminate = false;
            minuteObj.seconds.forEach((s) => { s.secCheckbox.checked = isChk; });
            syncHourCheckbox(hourObj);
            syncDayCheckbox(dayItem);
            syncFilterCheckbox(monthHeader.checkbox, monthDayCheckboxes);
            syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
            syncGpsMasterCheckbox();
            updateTrackFilters();
          });

          const minNode = document.createElement('div');
          minNode.className = 'tree-node';
          minNode.appendChild(minuteHeader.element);
          minNode.appendChild(minuteChildren);
          hourChildren.appendChild(minNode);
        });

        hourHeader.checkbox.addEventListener('change', () => {
          const isChk = hourHeader.checkbox.checked;
          hourHeader.checkbox.indeterminate = false;
          hourObj.minutes.forEach((m) => {
            m.minuteHeader.checkbox.checked = isChk;
            m.minuteHeader.checkbox.indeterminate = false;
            m.seconds.forEach((s) => { s.secCheckbox.checked = isChk; });
          });
          syncDayCheckbox(dayItem);
          syncFilterCheckbox(monthHeader.checkbox, monthDayCheckboxes);
          syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
          syncGpsMasterCheckbox();
          updateTrackFilters();
        });

        const hNode = document.createElement('div');
        hNode.className = 'tree-node';
        hNode.appendChild(hourHeader.element);
        hNode.appendChild(hourChildren);
        dayItem.dayChildren.appendChild(hNode);
      });
    } catch {
      dayItem.isLoaded = false;
      dayItem.dayChildren.innerHTML = '<div class="time-tree-msg time-tree-error">Błąd pobierania czasu. Kliknij ponownie.</div>';
    } finally {
      dayItem.isLoading = false;
    }
  }

  async function buildInlineTimeFilter(container) {
    const reqSeq = ++datesTreeRequestSeq;
    if (datesTreeAbortCtrl) {
      try { datesTreeAbortCtrl.abort(); } catch {}
      datesTreeAbortCtrl = null;
    }

    if (!isAuthenticated()) {
      container.innerHTML = '<span class="time-tree-msg">Zaloguj się w prawym panelu, aby zobaczyć swoje trasy.</span>';
      dayNodesRegistry.clear();
      allGpsDayCheckboxes.length = 0;
      allGpsYearCheckboxes.length = 0;
      syncGpsMasterCheckbox();
      if (map.getLayer('GPS / Ślad trasy')) map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
      if (map.getLayer('GPS / Ślad trasy / linie')) map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
      return;
    }

    try {
      const profileId = getActiveProfileId();
      const params = new URLSearchParams();
      if (profileId) params.set('profile_id', profileId);
      const qs = params.toString();

      const fetchCtrl = new AbortController();
      datesTreeAbortCtrl = fetchCtrl;
      const fetchTimeout = setTimeout(() => fetchCtrl.abort(), 30000);
      let raw;
      try {
        raw = await apiJson(`/api/dates-tree${qs ? `?${qs}` : ''}`, {
          method: 'GET',
          signal: fetchCtrl.signal,
          cache: 'no-store'
        });
      } finally {
        clearTimeout(fetchTimeout);
      }

      if (reqSeq !== datesTreeRequestSeq || !container.isConnected) return;
      const data = sanitizeDatesTree(raw);

      if (Object.keys(data).length === 0) {
        container.innerHTML = '<span class="time-tree-msg">Brak zarejestrowanych tras dla tego profilu w bazie danych.</span>';
        dayNodesRegistry.clear();
        allGpsDayCheckboxes.length = 0;
        allGpsYearCheckboxes.length = 0;
        syncGpsMasterCheckbox();
        if (map.getLayer('GPS / Ślad trasy')) map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
        if (map.getLayer('GPS / Ślad trasy / linie')) map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
        return;
      }

      container.innerHTML = '';
      dayNodesRegistry.clear();
      allGpsDayCheckboxes.length = 0;
      allGpsYearCheckboxes.length = 0;

      const sortedYears = Object.keys(data).sort((a, b) => (a === 'None' ? 1 : b === 'None' ? -1 : b.localeCompare(a)));
      sortedYears.forEach((year) => {
        const yearNode = document.createElement('div');
        yearNode.className = 'tree-node';
        const yearHeader = createFilterTreeNode(year === 'None' ? 'Rok: None' : `Rok: ${year}`, false, true);
        const yearChildren = document.createElement('div');
        yearChildren.className = 'node-children collapsed time-children-indent';
        bindFilterCollapse(yearHeader, yearChildren);

        allGpsYearCheckboxes.push(yearHeader.checkbox);
        const yearDayCheckboxes = [];

        const sortedMonths = Object.keys(data[year]).sort((a, b) => (a === 'None' ? 1 : b === 'None' ? -1 : b.localeCompare(a)));
        sortedMonths.forEach((month) => {
          const monthNode = document.createElement('div');
          monthNode.className = 'tree-node';
          const monthName = MONTH_NAMES[month] || month;
          const monthHeader = createFilterTreeNode(month === 'None' ? 'Miesiąc: None' : `Miesiąc: ${monthName} (${month})`, false, true);
          const monthChildren = document.createElement('div');
          monthChildren.className = 'node-children collapsed time-children-indent';
          bindFilterCollapse(monthHeader, monthChildren);

          const monthDayCheckboxes = [];
          const sortedDays = data[year][month].slice().sort((a, b) => (a === 'None' ? 1 : b === 'None' ? -1 : b.localeCompare(a)));

          sortedDays.forEach((day) => {
            const isNone = year === 'None' || month === 'None' || day === 'None';
            const dateStr = isNone ? 'None' : `${year}-${month}-${day}`;
            const dayHeader = createFilterTreeNode(day === 'None' ? 'Dzień: None' : `Dzień: ${day}`, false, true);
            dayHeader.checkbox.value = dateStr;
            dayHeader.checkbox.dataset.date = dateStr;

            const btnDeleteDay = document.createElement('button');
            btnDeleteDay.className = 'btn-day-delete';
            btnDeleteDay.type = 'button';
            btnDeleteDay.innerHTML = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-2 14H7L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4h6v2"/></svg>';
            btnDeleteDay.title = `Trwale usuń wszystkie punkty z dnia ${dateStr}`;
            btnDeleteDay.setAttribute('aria-label', `Usuń punkty z dnia ${dateStr}`);
            btnDeleteDay.addEventListener('click', async (e) => {
              e.stopPropagation();
              const profileName = getActiveProfileName();
              if (!window.confirm(`Czy na pewno chcesz bezpowrotnie usunąć WSZYSTKIE punkty GPS z dnia ${dateStr} dla profilu "${profileName}"?\n\nTej operacji nie można cofnąć.`)) {
                return;
              }
              btnDeleteDay.disabled = true;
              btnDeleteDay.textContent = '...';
              try {
                const delParams = new URLSearchParams({ day: dateStr });
                const curProf = getActiveProfileId();
                if (curProf) delParams.set('profile_id', curProf);
                const resData = await apiJson(`/api/epochs/day?${delParams.toString()}`, { method: 'DELETE' });
                clearSatelliteLayers(map);
                events.emit(EVENTS.EPOCHS_DELETED, { day: dateStr });
                resetTrackStateAndRebuild(true);
                window.alert(`Trwale usunięto ${resData.deleted_count || 0} punktów z dnia ${dateStr}.`);
              } catch (err) {
                window.alert(`Nie udało się usunąć dnia: ${err.message}`);
                btnDeleteDay.disabled = false;
                btnDeleteDay.innerHTML = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-2 14H7L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4h6v2"/></svg>';
              }
            });
            dayHeader.element.insertBefore(btnDeleteDay, dayHeader.arrow);

            const dayChildren = document.createElement('div');
            dayChildren.className = 'node-children collapsed time-children-indent';
            bindFilterCollapse(dayHeader, dayChildren);

            const dayNode = document.createElement('div');
            dayNode.className = 'tree-node';
            dayNode.appendChild(dayHeader.element);
            dayNode.appendChild(dayChildren);
            monthChildren.appendChild(dayNode);

            const dayItem = {
              dateStr,
              monthKey: isNone ? 'None-None' : `${year}-${month}`,
              dayHeader,
              dayChildren,
              isLoaded: false,
              isLoading: false,
              hours: []
            };
            dayNodesRegistry.set(dateStr, dayItem);
            monthDayCheckboxes.push(dayHeader.checkbox);
            yearDayCheckboxes.push(dayHeader.checkbox);
            allGpsDayCheckboxes.push(dayHeader.checkbox);

            dayHeader.arrow.addEventListener('click', () => {
              expandDayNode(dayItem, monthHeader, yearHeader, monthDayCheckboxes, yearDayCheckboxes);
            });
            dayHeader.element.addEventListener('click', (e) => {
              if (e.target !== dayHeader.checkbox && !e.target.closest('.btn-day-delete')) {
                expandDayNode(dayItem, monthHeader, yearHeader, monthDayCheckboxes, yearDayCheckboxes);
              }
            });

            dayHeader.checkbox.addEventListener('change', () => {
              const isChecked = dayHeader.checkbox.checked;
              dayHeader.checkbox.indeterminate = false;
              if (dayItem.isLoaded) {
                dayItem.hours.forEach((h) => {
                  h.hourHeader.checkbox.checked = isChecked;
                  h.hourHeader.checkbox.indeterminate = false;
                  h.minutes.forEach((m) => {
                    m.minuteHeader.checkbox.checked = isChecked;
                    m.minuteHeader.checkbox.indeterminate = false;
                    m.seconds.forEach((s) => { s.secCheckbox.checked = isChecked; });
                  });
                });
              }
              syncFilterCheckbox(monthHeader.checkbox, monthDayCheckboxes);
              syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
              syncGpsMasterCheckbox();
              updateTrackFilters();
            });
          });

          monthHeader.checkbox.addEventListener('change', () => {
            const isChecked = monthHeader.checkbox.checked;
            monthHeader.checkbox.indeterminate = false;
            monthDayCheckboxes.forEach((cb) => {
              cb.checked = isChecked;
              cb.indeterminate = false;
              const dItem = dayNodesRegistry.get(cb.dataset.date);
              if (dItem?.isLoaded) {
                dItem.hours.forEach((h) => {
                  h.hourHeader.checkbox.checked = isChecked;
                  h.hourHeader.checkbox.indeterminate = false;
                  h.minutes.forEach((m) => {
                    m.minuteHeader.checkbox.checked = isChecked;
                    m.minuteHeader.checkbox.indeterminate = false;
                    m.seconds.forEach((s) => { s.secCheckbox.checked = isChecked; });
                  });
                });
              }
            });
            syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
            syncGpsMasterCheckbox();
            updateTrackFilters();
          });

          monthNode.appendChild(monthHeader.element);
          monthNode.appendChild(monthChildren);
          yearChildren.appendChild(monthNode);
        });

        yearHeader.checkbox.addEventListener('change', () => {
          const isChecked = yearHeader.checkbox.checked;
          yearHeader.checkbox.indeterminate = false;
          yearChildren.querySelectorAll('.node-header input[type="checkbox"]').forEach((cb) => {
            cb.checked = isChecked;
            cb.indeterminate = false;
          });
          yearDayCheckboxes.forEach((cb) => {
            const dItem = dayNodesRegistry.get(cb.dataset.date);
            if (dItem?.isLoaded) {
              dItem.hours.forEach((h) => {
                h.hourHeader.checkbox.checked = isChecked;
                h.hourHeader.checkbox.indeterminate = false;
                h.minutes.forEach((m) => {
                  m.minuteHeader.checkbox.checked = isChecked;
                  m.minuteHeader.checkbox.indeterminate = false;
                  m.seconds.forEach((s) => { s.secCheckbox.checked = isChecked; });
                });
              });
            }
          });
          syncGpsMasterCheckbox();
          updateTrackFilters();
        });

        yearNode.appendChild(yearHeader.element);
        yearNode.appendChild(yearChildren);
        container.appendChild(yearNode);
      });

      ensureBaseTrackLayers();

      if (gpsMasterDesiredState !== null) {
        dayNodesRegistry.forEach((d) => {
          d.dayHeader.checkbox.checked = gpsMasterDesiredState;
          d.dayHeader.checkbox.indeterminate = false;
        });
        allGpsYearCheckboxes.forEach((c) => {
          c.checked = gpsMasterDesiredState;
          c.indeterminate = false;
        });
        container.querySelectorAll('.node-header input[type="checkbox"]').forEach((c) => {
          c.checked = gpsMasterDesiredState;
          c.indeterminate = false;
        });
      }
      syncGpsMasterCheckbox();
      updateTrackFilters(true);
      updateTrackTilesSource(false);
    } catch (err) {
      if (reqSeq !== datesTreeRequestSeq || !container.isConnected) return;
      const isTimeout = err.name === 'AbortError';
      container.innerHTML = `<span class="time-tree-msg time-tree-error">${isTimeout ? 'Przekroczono limit czasu połączenia z serwerem.' : 'Brak połączenia z API dat.'}</span>`;
    }
  }

  function bindGpsMasterCheckbox(cb) {
    gpsMasterCheckbox = cb;
    if (!gpsMasterCheckbox) return;

    gpsMasterCheckbox.addEventListener('change', () => {
      const isChecked = gpsMasterCheckbox.checked;
      gpsMasterCheckbox.indeterminate = false;
      gpsMasterDesiredState = isChecked;

      dayNodesRegistry.forEach((dayItem) => {
        dayItem.dayHeader.checkbox.checked = isChecked;
        dayItem.dayHeader.checkbox.indeterminate = false;
        if (dayItem.isLoaded) {
          dayItem.hours.forEach((h) => {
            h.hourHeader.checkbox.checked = isChecked;
            h.hourHeader.checkbox.indeterminate = false;
            h.minutes.forEach((m) => {
              m.minuteHeader.checkbox.checked = isChecked;
              m.minuteHeader.checkbox.indeterminate = false;
              m.seconds.forEach((s) => { s.secCheckbox.checked = isChecked; });
            });
          });
        }
      });

      allGpsYearCheckboxes.forEach((c) => {
        c.checked = isChecked;
        c.indeterminate = false;
      });

      const timeHolder = document.querySelector('.time-filter-section');
      if (timeHolder) {
        timeHolder.querySelectorAll('.node-header input[type="checkbox"]').forEach((c) => {
          c.checked = isChecked;
          c.indeterminate = false;
        });
      }

      updateTrackFilters();
    });

    syncGpsMasterCheckbox();
  }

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
      if (
        layer.id === 'bg' ||
        layer.id.endsWith('-outline-line') ||
        layer.id === 'Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki' ||
        layer.id.startsWith('sat-') ||
        layer.id.startsWith('playback-') ||
        layer.id.startsWith('GPS / Ślad trasy / ') ||
        layer.id.startsWith('osm-traversed-') ||
        layer.id.startsWith('global-') ||
        layer.id.startsWith('Budynki') ||
        layer.id.startsWith('Podkłady') ||
        layer.id.startsWith('nnaper-') ||
        layer.id.startsWith('inline-') ||
        layer.id.startsWith('user-location-') ||
        layer.id.startsWith('discovery-') ||
        (layer.id.startsWith('GPS / ') && layer.id !== 'GPS / Ślad trasy') ||
        layer.id === 'GPS'
      ) {
        return;
      }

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
      if (pa !== pb) return pa - pb;
      return a.localeCompare(b, 'pl');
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
      let initialCatChecked = isGpsGroup ? false : true;
      if (cfg.categories && cfg.categories[groupName] !== undefined) {
        initialCatChecked = Boolean(cfg.categories[groupName]);
      }
      pCheckbox.checked = initialCatChecked;
      pCheckbox.addEventListener('click', (e) => e.stopPropagation());

      const pTitle = document.createElement('span');
      pTitle.textContent = isGpsGroup ? 'Ślady GPS' : groupName;

      label.appendChild(dragHandle);
      label.appendChild(pCheckbox);
      label.appendChild(pTitle);

      const arrow = document.createElement('span');
      arrow.className = isGpsGroup ? 'arrow' : 'arrow collapsed';
      arrow.innerHTML = '&#9660;';

      header.appendChild(label);
      header.appendChild(arrow);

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
            if (document.body.classList.contains('playback-mode')) {
              events.emit(EVENTS.PLAYBACK_CLOSE);
            } else {
              events.emit(EVENTS.PLAYBACK_OPEN);
            }
          });
          timeSection.appendChild(replayBtn);

          const timeTitle = document.createElement('span');
          timeTitle.className = 'time-filter-title';
          timeTitle.textContent = 'FILTR CZASU:';
          const timeTreeHolder = document.createElement('div');
          timeTreeHolder.innerHTML = '<em class="time-tree-msg">Ładowanie dat...</em>';
          timeSection.appendChild(timeTitle);
          timeSection.appendChild(timeTreeHolder);
          leafBox.appendChild(timeSection);
          buildInlineTimeFilter(timeTreeHolder);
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
          leftDiv.appendChild(cCheckbox);

          const cTitle = document.createElement('span');
          cTitle.className = 'layer-title-text';
          cTitle.textContent = child.title;
          cTitle.title = child.id;
          cTitle.addEventListener('click', (e) => {
            e.stopPropagation();
            cCheckbox.checked = !cCheckbox.checked;
            cCheckbox.dispatchEvent(new Event('change'));
          });
          leftDiv.appendChild(cTitle);
          leaf.appendChild(leftDiv);
          leafBox.appendChild(leaf);

          cCheckbox.addEventListener('change', () => {
            const vis = cCheckbox.checked ? 'visible' : 'none';
            if (map.getLayer(child.id)) map.setLayoutProperty(child.id, 'visibility', vis);
            syncGlobalMirrorVisibility(map, child.id, vis);
            if (map.getLayer(`${child.id}-outline-line`)) map.setLayoutProperty(`${child.id}-outline-line`, 'visibility', vis);
            if (child.id === 'Infrastruktura drogowa/Odcinkowe pomiary prędkości' && map.getLayer('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki')) {
              map.setLayoutProperty('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki', 'visibility', vis);
              updateLayerProperty('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki', { visibility: vis });
            }
            updateLayerProperty(child.id, { visibility: vis });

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
        bindGpsMasterCheckbox(pCheckbox);
      } else if (childInputs.length > 0) {
        const checkedCount = childInputs.filter((i) => i.checked).length;
        pCheckbox.checked = checkedCount === childInputs.length;
        pCheckbox.indeterminate = checkedCount > 0 && checkedCount < childInputs.length;

        pCheckbox.addEventListener('change', () => {
          const isChecked = pCheckbox.checked;
          pCheckbox.indeterminate = false;
          updateCategoryVisibility(groupName, isChecked);

          childInputs.forEach((ci, idx) => {
            ci.checked = isChecked;
            const targetId = childList[idx].id;
            const vis = isChecked ? 'visible' : 'none';
            if (map.getLayer(targetId)) map.setLayoutProperty(targetId, 'visibility', vis);
            syncGlobalMirrorVisibility(map, targetId, vis);
            if (map.getLayer(`${targetId}-outline-line`)) map.setLayoutProperty(`${targetId}-outline-line`, 'visibility', vis);
            if (targetId === 'Infrastruktura drogowa/Odcinkowe pomiary prędkości' && map.getLayer('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki')) {
              map.setLayoutProperty('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki', 'visibility', vis);
              updateLayerProperty('Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki', { visibility: vis });
            }
            updateLayerProperty(targetId, { visibility: vis });
          });
        });
      }

      node.appendChild(header);
      node.appendChild(childrenBox);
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
      // No-op hook placeholder if caller needs post-build notification
    }
  }

  function autoBuildTree() {
    ensureBaseTrackLayers();
    applyCustomizationsToMap(map);
    buildLayerTree('tree-container');
    sync3DButtonsUI();
  }

  function resetTrackStateAndRebuild(forceTileRefresh = false) {
    dayNodesRegistry.clear();
    allGpsDayCheckboxes.length = 0;
    allGpsYearCheckboxes.length = 0;
    lastTrackTilesUrl = '';
    lastActiveDaysParam = null;
    if (forceTileRefresh) trackTilesVersion = Date.now();
    if (gpsMasterDesiredState !== true) {
      if (map.getLayer('GPS / Ślad trasy')) map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
      if (map.getLayer('GPS / Ślad trasy / linie')) map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
    }
    autoBuildTree();
  }

  function getActiveSelectedDays() {
    const days = [];
    dayNodesRegistry.forEach((item, dateStr) => {
      if ((item.dayHeader.checkbox.checked || item.dayHeader.checkbox.indeterminate) && /^\d{4}-\d{2}-\d{2}$/.test(dateStr)) {
        days.push(dateStr);
      }
    });
    return days;
  }

  events.on(EVENTS.AUTH_CHANGED, () => resetTrackStateAndRebuild(false));
  events.on(EVENTS.PROFILE_CHANGED, () => {
    syncGroupOrderUI('tree-container');
    resetTrackStateAndRebuild(false);
  });
  events.on(EVENTS.TRACKS_UPDATED, () => resetTrackStateAndRebuild(true));
  events.on(EVENTS.LAYER_CONFIG_CHANGED, () => sync3DButtonsUI());

  if (typeof window !== 'undefined') {
    window.addEventListener('storage', (e) => {
      if (e.key === LAYER_STORAGE_KEY || e.key === 'nnaper_layer_groups_order') {
        applyCustomizationsToMap(map);
        syncTreeUI('tree-container');
        syncGroupOrderUI('tree-container');
        sync3DButtonsUI();
      }
    });
  }

  return {
    autoBuildTree,
    buildLayerTree,
    syncTreeUI,
    syncGroupOrderUI,
    updateTrackFilters,
    updateTrackTilesSource,
    updateTrackPaintProperty,
    getTrackBaseColor: () => trackBaseColor,
    getActiveSelectedDays,
    resetTrackStateAndRebuild
  };
}
