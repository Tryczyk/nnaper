import { apiJson } from '../core/api.js';
import { events, EVENTS } from '../core/events.js';
import { MONTH_NAMES, sanitizeDatesTree } from '../core/geo.js';
import { getActiveProfileId, getActiveProfileName, isAuthenticated } from '../features/auth/session.js';
import { clearSatelliteLayers } from './satellites.js';
import {
  bindFilterCollapse,
  cascadeLoadedDayChecked,
  createFilterTreeNode,
  createGpsMasterBinder,
  syncDayCheckbox,
  syncFilterCheckbox,
  syncHourCheckbox,
  syncMinuteCheckbox
} from './layer-tree-timefilter-dom.js';

const DELETE_SVG = '<svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-2 14H7L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/><path d="M9 6V4h6v2"/></svg>';

export function createTimeFilterController(state, { map, tracks, onResetRebuild }) {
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
            leaf.append(secCheckbox, secLabel);
            minuteChildren.appendChild(leaf);

            minuteObj.seconds.push({ second, secCheckbox, value: secValue });
            secCheckbox.addEventListener('change', () => {
              syncMinuteCheckbox(minuteObj);
              syncHourCheckbox(hourObj);
              syncDayCheckbox(dayItem);
              syncFilterCheckbox(monthHeader.checkbox, monthDayCheckboxes);
              syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
              tracks.syncGpsMasterCheckbox();
              tracks.updateTrackFilters();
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
            tracks.syncGpsMasterCheckbox();
            tracks.updateTrackFilters();
          });

          const minNode = document.createElement('div');
          minNode.className = 'tree-node';
          minNode.append(minuteHeader.element, minuteChildren);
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
          tracks.syncGpsMasterCheckbox();
          tracks.updateTrackFilters();
        });

        const hNode = document.createElement('div');
        hNode.className = 'tree-node';
        hNode.append(hourHeader.element, hourChildren);
        dayItem.dayChildren.appendChild(hNode);
      });
    } catch {
      dayItem.isLoaded = false;
      dayItem.dayChildren.innerHTML = '<div class="time-tree-msg time-tree-error">Błąd pobierania czasu. Kliknij ponownie.</div>';
    } finally {
      dayItem.isLoading = false;
    }
  }

  function clearTimeState(container, msgHtml) {
    container.innerHTML = msgHtml;
    state.dayNodesRegistry.clear();
    state.allGpsDayCheckboxes.length = 0;
    state.allGpsYearCheckboxes.length = 0;
    tracks.syncGpsMasterCheckbox();
    if (map.getLayer('GPS / Ślad trasy')) map.setLayoutProperty('GPS / Ślad trasy', 'visibility', 'none');
    if (map.getLayer('GPS / Ślad trasy / linie')) map.setLayoutProperty('GPS / Ślad trasy / linie', 'visibility', 'none');
  }

  async function buildInlineTimeFilter(container) {
    const reqSeq = ++state.datesTreeRequestSeq;
    if (state.datesTreeAbortCtrl) {
      try { state.datesTreeAbortCtrl.abort(); } catch {}
      state.datesTreeAbortCtrl = null;
    }

    if (!isAuthenticated()) {
      clearTimeState(container, '<span class="time-tree-msg">Zaloguj się w prawym panelu, aby zobaczyć swoje trasy.</span>');
      return;
    }

    try {
      const profileId = getActiveProfileId();
      const params = new URLSearchParams();
      if (profileId) params.set('profile_id', profileId);
      const qs = params.toString();

      const fetchCtrl = new AbortController();
      state.datesTreeAbortCtrl = fetchCtrl;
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

      if (reqSeq !== state.datesTreeRequestSeq || !container.isConnected) return;
      const data = sanitizeDatesTree(raw);
      if (Object.keys(data).length === 0) {
        clearTimeState(container, '<span class="time-tree-msg">Brak zarejestrowanych tras dla tego profilu w bazie danych.</span>');
        return;
      }

      container.innerHTML = '';
      state.dayNodesRegistry.clear();
      state.allGpsDayCheckboxes.length = 0;
      state.allGpsYearCheckboxes.length = 0;

      const sortedYears = Object.keys(data).sort((a, b) => (a === 'None' ? 1 : b === 'None' ? -1 : b.localeCompare(a)));
      sortedYears.forEach((year) => {
        const yearNode = document.createElement('div');
        yearNode.className = 'tree-node';
        const yearHeader = createFilterTreeNode(year === 'None' ? 'Rok: None' : `Rok: ${year}`, false, true);
        const yearChildren = document.createElement('div');
        yearChildren.className = 'node-children collapsed time-children-indent';
        bindFilterCollapse(yearHeader, yearChildren);

        state.allGpsYearCheckboxes.push(yearHeader.checkbox);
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
            btnDeleteDay.innerHTML = DELETE_SVG;
            btnDeleteDay.title = `Trwale usuń wszystkie punkty z dnia ${dateStr}`;
            btnDeleteDay.setAttribute('aria-label', `Usuń punkty z dnia ${dateStr}`);
            btnDeleteDay.addEventListener('click', async (e) => {
              e.stopPropagation();
              const profileName = getActiveProfileName();
              if (!window.confirm(`Czy na pewno chcesz bezpowrotnie usunąć WSZYSTKIE punkty GPS z dnia ${dateStr} dla profilu "${profileName}"?\n\nTej operacji nie można cofnąć.`)) return;
              btnDeleteDay.disabled = true;
              btnDeleteDay.textContent = '...';
              try {
                const delParams = new URLSearchParams({ day: dateStr });
                const curProf = getActiveProfileId();
                if (curProf) delParams.set('profile_id', curProf);
                const resData = await apiJson(`/api/epochs/day?${delParams.toString()}`, { method: 'DELETE' });
                clearSatelliteLayers(map);
                events.emit(EVENTS.EPOCHS_DELETED, { day: dateStr });
                onResetRebuild(true);
                window.alert(`Trwale usunięto ${resData.deleted_count || 0} punktów z dnia ${dateStr}.`);
              } catch (err) {
                window.alert(`Nie udało się usunąć dnia: ${err.message}`);
                btnDeleteDay.disabled = false;
                btnDeleteDay.innerHTML = DELETE_SVG;
              }
            });
            dayHeader.element.insertBefore(btnDeleteDay, dayHeader.arrow);

            const dayChildren = document.createElement('div');
            dayChildren.className = 'node-children collapsed time-children-indent';
            bindFilterCollapse(dayHeader, dayChildren);

            const dayNode = document.createElement('div');
            dayNode.className = 'tree-node';
            dayNode.append(dayHeader.element, dayChildren);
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
            state.dayNodesRegistry.set(dateStr, dayItem);
            monthDayCheckboxes.push(dayHeader.checkbox);
            yearDayCheckboxes.push(dayHeader.checkbox);
            state.allGpsDayCheckboxes.push(dayHeader.checkbox);

            dayHeader.arrow.addEventListener('click', () => expandDayNode(dayItem, monthHeader, yearHeader, monthDayCheckboxes, yearDayCheckboxes));
            dayHeader.element.addEventListener('click', (e) => {
              if (e.target !== dayHeader.checkbox && !e.target.closest('.btn-day-delete')) {
                expandDayNode(dayItem, monthHeader, yearHeader, monthDayCheckboxes, yearDayCheckboxes);
              }
            });

            dayHeader.checkbox.addEventListener('change', () => {
              dayHeader.checkbox.indeterminate = false;
              cascadeLoadedDayChecked(dayItem, dayHeader.checkbox.checked);
              syncFilterCheckbox(monthHeader.checkbox, monthDayCheckboxes);
              syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
              tracks.syncGpsMasterCheckbox();
              tracks.updateTrackFilters();
            });
          });

          monthHeader.checkbox.addEventListener('change', () => {
            const isChecked = monthHeader.checkbox.checked;
            monthHeader.checkbox.indeterminate = false;
            monthDayCheckboxes.forEach((cb) => {
              cb.checked = isChecked;
              cb.indeterminate = false;
              cascadeLoadedDayChecked(state.dayNodesRegistry.get(cb.dataset.date), isChecked);
            });
            syncFilterCheckbox(yearHeader.checkbox, yearDayCheckboxes);
            tracks.syncGpsMasterCheckbox();
            tracks.updateTrackFilters();
          });

          monthNode.append(monthHeader.element, monthChildren);
          yearChildren.appendChild(monthNode);
        });

        yearHeader.checkbox.addEventListener('change', () => {
          const isChecked = yearHeader.checkbox.checked;
          yearHeader.checkbox.indeterminate = false;
          yearChildren.querySelectorAll('.node-header input[type="checkbox"]').forEach((cb) => {
            cb.checked = isChecked;
            cb.indeterminate = false;
          });
          yearDayCheckboxes.forEach((cb) => cascadeLoadedDayChecked(state.dayNodesRegistry.get(cb.dataset.date), isChecked));
          tracks.syncGpsMasterCheckbox();
          tracks.updateTrackFilters();
        });

        yearNode.append(yearHeader.element, yearChildren);
        container.appendChild(yearNode);
      });

      tracks.ensureBaseTrackLayers();

      if (state.gpsMasterDesiredState !== null) {
        state.dayNodesRegistry.forEach((d) => {
          d.dayHeader.checkbox.checked = state.gpsMasterDesiredState;
          d.dayHeader.checkbox.indeterminate = false;
        });
        state.allGpsYearCheckboxes.forEach((c) => {
          c.checked = state.gpsMasterDesiredState;
          c.indeterminate = false;
        });
        container.querySelectorAll('.node-header input[type="checkbox"]').forEach((c) => {
          c.checked = state.gpsMasterDesiredState;
          c.indeterminate = false;
        });
      }
      tracks.syncGpsMasterCheckbox();
      tracks.updateTrackFilters(true);
      tracks.updateTrackTilesSource(false);
    } catch (err) {
      if (reqSeq !== state.datesTreeRequestSeq || !container.isConnected) return;
      const isTimeout = err.name === 'AbortError';
      container.innerHTML = `<span class="time-tree-msg time-tree-error">${isTimeout ? 'Przekroczono limit czasu połączenia z serwerem.' : 'Brak połączenia z API dat.'}</span>`;
    }
  }

  const bindGpsMasterCheckbox = createGpsMasterBinder(state, tracks);

  return { buildInlineTimeFilter, bindGpsMasterCheckbox };
}
