export function createFilterTreeNode(title, checked = true, collapsed = true) {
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
  label.append(checkbox, text);
  const arrow = document.createElement('span');
  arrow.className = collapsed ? 'arrow collapsed' : 'arrow';
  arrow.innerHTML = '&#9660;';
  header.append(label, arrow);
  return { element: header, checkbox, arrow };
}

export function bindFilterCollapse(nodeObj, childrenBox) {
  nodeObj.element.addEventListener('click', (e) => {
    if (e.target === nodeObj.checkbox) return;
    childrenBox.classList.toggle('collapsed');
    nodeObj.arrow.classList.toggle('collapsed');
  });
}

export function syncFilterCheckbox(parentCheckbox, childCheckboxes) {
  const checked = childCheckboxes.filter((c) => c.checked).length;
  parentCheckbox.checked = checked === childCheckboxes.length;
  parentCheckbox.indeterminate = checked > 0 && checked < childCheckboxes.length;
}

export function syncMinuteCheckbox(minObj) {
  const checked = minObj.seconds.filter((s) => s.secCheckbox.checked).length;
  minObj.minuteHeader.checkbox.checked = checked === minObj.seconds.length;
  minObj.minuteHeader.checkbox.indeterminate = checked > 0 && checked < minObj.seconds.length;
}

export function syncHourCheckbox(hourObj) {
  const allSecs = hourObj.minutes.flatMap((m) => m.seconds);
  const checked = allSecs.filter((s) => s.secCheckbox.checked).length;
  hourObj.hourHeader.checkbox.checked = checked === allSecs.length;
  hourObj.hourHeader.checkbox.indeterminate = checked > 0 && checked < allSecs.length;
}

export function syncDayCheckbox(dayItem) {
  if (!dayItem.isLoaded) return;
  const allSecs = dayItem.hours.flatMap((h) => h.minutes.flatMap((m) => m.seconds));
  if (allSecs.length === 0) return;
  const checked = allSecs.filter((s) => s.secCheckbox.checked).length;
  dayItem.dayHeader.checkbox.checked = checked === allSecs.length;
  dayItem.dayHeader.checkbox.indeterminate = checked > 0 && checked < allSecs.length;
}

export function cascadeLoadedDayChecked(dayItem, isChecked) {
  if (!dayItem?.isLoaded) return;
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

export function createGpsMasterBinder(state, tracks) {
  return function bindGpsMasterCheckbox(cb) {
    state.gpsMasterCheckbox = cb;
    if (!cb) return;
    cb.addEventListener('change', () => {
      const isChecked = cb.checked;
      cb.indeterminate = false;
      state.gpsMasterDesiredState = isChecked;
      state.dayNodesRegistry.forEach((dayItem) => {
        dayItem.dayHeader.checkbox.checked = isChecked;
        dayItem.dayHeader.checkbox.indeterminate = false;
        cascadeLoadedDayChecked(dayItem, isChecked);
      });
      state.allGpsYearCheckboxes.forEach((c) => {
        c.checked = isChecked;
        c.indeterminate = false;
      });
      document.querySelectorAll('.time-filter-section .node-header input[type="checkbox"]').forEach((c) => {
        c.checked = isChecked;
        c.indeterminate = false;
      });
      tracks.updateTrackFilters();
    });
    tracks.syncGpsMasterCheckbox();
  };
}
