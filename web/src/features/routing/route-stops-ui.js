import { bindVerticalItemDrag } from '../../core/drag-drop.js';
import {
  assignPointColor,
  inlineRoutePlaceLabel,
  normalizePointTypes,
  parseInlinePhotonFeature
} from './route-geometry.js';
import { getCachedSavedPlaces, iconGlyph } from './saved-items.js';

export function createRouteStopsUi({
  routePlannerStops,
  routePlannerHint,
  geocoder,
  colorSeqRef,
  getPoints,
  onPointsChanged,
  onScheduleRecalc,
  onSyncGoogleOutput
}) {
  let routeStartRequestId = 0;
  let routeStartAbortController = null;
  let inlineSearchDebounceTimer = null;

  function updateInlineSuggestionsHighlight(suggestions, highlightedIndex) {
    Array.from(suggestions.children).forEach((el, idx) => el.classList.toggle('active', idx === highlightedIndex));
  }

  function selectInlinePlace(point, place, input, suggestions) {
    point.place = place;
    input.value = place.display_name;
    suggestions.innerHTML = '';
    input._searchResults = [];
    input._highlightedIndex = -1;
    if (routePlannerHint) routePlannerHint.textContent = 'Punkt wybrany.';
    onPointsChanged();
    onScheduleRecalc();

    const nextEmptyIdx = getPoints().findIndex((p) => !p.place);
    if (nextEmptyIdx !== -1 && routePlannerStops) {
      const nextInput = routePlannerStops.querySelector(`[data-point-index="${nextEmptyIdx}"] input`);
      if (nextInput && nextInput !== input) nextInput.focus();
    }
  }

  function renderInlineSearchSuggestions(features, input, point, suggestions, requestId) {
    if (requestId !== routeStartRequestId) return;
    suggestions.innerHTML = '';
    const places = (Array.isArray(features) ? features : []).map(parseInlinePhotonFeature).filter(Boolean).slice(0, 6);
    input._searchResults = places;
    input._highlightedIndex = -1;

    places.forEach((place, index) => {
      const item = document.createElement('div');
      item.className = 'route-start-suggestion';
      item.textContent = place.display_name;
      item.addEventListener('mousedown', (e) => {
        e.preventDefault();
        e.stopPropagation();
        selectInlinePlace(point, place, input, suggestions);
      });
      item.addEventListener('mouseenter', () => {
        input._highlightedIndex = index;
        updateInlineSuggestionsHighlight(suggestions, index);
      });
      suggestions.appendChild(item);
    });
    if (routePlannerHint) {
      routePlannerHint.textContent = places.length ? 'Wybierz podpowiedź z listy lub naciśnij Enter.' : 'Nie znaleziono adresu.';
    }
  }

  function setupRouteInputEvents(input, point, suggestions) {
    input._searchResults = [];
    input._highlightedIndex = -1;

    input.addEventListener('focus', () => {
      if (input.value.trim()) return;
      const saved = getCachedSavedPlaces();
      if (!saved.length) return;
      suggestions.innerHTML = '';
      saved.slice(0, 6).forEach((sp) => {
        const item = document.createElement('div');
        item.className = 'route-start-suggestion route-saved-suggestion';
        item.textContent = `[${iconGlyph(sp.icon)}] ${sp.name}${sp.address ? ` — ${sp.address}` : ''}`;
        item.addEventListener('mousedown', (e) => {
          e.preventDefault();
          e.stopPropagation();
          selectInlinePlace(point, {
            name: sp.name,
            display_name: sp.name,
            lat: sp.lat,
            lon: sp.lon
          }, input, suggestions);
        });
        suggestions.appendChild(item);
      });
    });

    input.addEventListener('blur', () => {
      setTimeout(() => {
        if (!suggestions.contains(document.activeElement)) {
          suggestions.innerHTML = '';
        }
      }, 150);
    });

    input.addEventListener('input', () => {
      clearTimeout(inlineSearchDebounceTimer);
      const query = input.value.trim();
      const requestId = ++routeStartRequestId;
      if (routeStartAbortController) routeStartAbortController.abort();
      suggestions.innerHTML = '';
      input._searchResults = [];
      input._highlightedIndex = -1;

      if (!query) {
        point.place = null;
        if (routePlannerHint) routePlannerHint.textContent = 'Wpisz miejsce startu.';
        onPointsChanged(true);
        onScheduleRecalc();
        return;
      }

      if (routePlannerHint) routePlannerHint.textContent = 'Wyszukiwanie...';
      inlineSearchDebounceTimer = setTimeout(async () => {
        routeStartAbortController = new AbortController();
        const timer = setTimeout(() => routeStartAbortController.abort(), 4000);
        try {
          const features = await geocoder.fetchInlineGeocodeFeatures(query, routeStartAbortController.signal);
          clearTimeout(timer);
          if (requestId !== routeStartRequestId) return;
          renderInlineSearchSuggestions(features, input, point, suggestions, requestId);
        } catch (err) {
          clearTimeout(timer);
          if (err.name === 'AbortError' && requestId !== routeStartRequestId) return;
          if (requestId !== routeStartRequestId) return;
          suggestions.innerHTML = '';
          if (routePlannerHint) routePlannerHint.textContent = 'Nie udało się wyszukać adresu (serwer geokodowania nie odpowiada).';
        }
      }, 250);
    });

    input.addEventListener('keydown', async (e) => {
      const results = input._searchResults || [];
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || (e.key === 'Tab' && results.length > 0)) {
        if (!results.length) return;
        e.preventDefault();
        const dir = (e.key === 'ArrowUp' || (e.key === 'Tab' && e.shiftKey)) ? -1 : 1;
        input._highlightedIndex = (input._highlightedIndex + dir + results.length) % results.length;
        updateInlineSuggestionsHighlight(suggestions, input._highlightedIndex);
        suggestions.children[input._highlightedIndex]?.scrollIntoView({ block: 'nearest' });
      } else if (e.key === 'Enter') {
        e.preventDefault();
        const query = input.value.trim();
        if (!query) return;
        if (results.length > 0) {
          selectInlinePlace(point, results[input._highlightedIndex >= 0 ? input._highlightedIndex : 0], input, suggestions);
          return;
        }
        clearTimeout(inlineSearchDebounceTimer);
        if (routePlannerHint) routePlannerHint.textContent = 'Wyszukiwanie...';
        try {
          const ctrl = new AbortController();
          const timer = setTimeout(() => ctrl.abort(), 4000);
          const raw = await geocoder.fetchInlineGeocodeFeatures(query, ctrl.signal);
          clearTimeout(timer);
          const parsed = raw.map(parseInlinePhotonFeature).filter(Boolean);
          if (parsed.length > 0) selectInlinePlace(point, parsed[0], input, suggestions);
          else if (routePlannerHint) routePlannerHint.textContent = 'Nie znaleziono adresu.';
        } catch {
          if (routePlannerHint) routePlannerHint.textContent = 'Nie udało się wyszukać adresu.';
        }
      } else if (e.key === 'Escape' && suggestions.children.length > 0) {
        e.stopPropagation();
        suggestions.innerHTML = '';
        input._searchResults = [];
        input._highlightedIndex = -1;
      }
    });
  }

  function reorderInlinePoints(fromIndex, toIndex) {
    const pts = getPoints();
    if (fromIndex === toIndex || fromIndex < 0 || toIndex < 0 || fromIndex >= pts.length || toIndex >= pts.length) return;
    routePlannerStops?.querySelectorAll('.route-point-row input.route-field').forEach((inp, idx) => {
      if (pts[idx] && !pts[idx].place && inp.value) {
        pts[idx]._pendingQuery = inp.value;
      }
    });
    const [point] = pts.splice(fromIndex, 1);
    pts.splice(toIndex, 0, point);
    normalizePointTypes(pts);
    onPointsChanged();
    onScheduleRecalc();
  }

  function renderInlineRouteLists() {
    if (!routePlannerStops) return;
    const pts = getPoints();
    routePlannerStops.innerHTML = '';

    if (!pts.length) {
      const emptyBox = document.createElement('div');
      emptyBox.className = 'route-empty-stops';
      const emptyPlus = document.createElement('button');
      emptyPlus.type = 'button';
      emptyPlus.className = 'menu-action-btn';
      emptyPlus.textContent = '+ Dodaj punkt startowy';
      emptyPlus.addEventListener('click', () => {
        colorSeqRef.value = 0;
        const p = { type: 'start', place: null };
        assignPointColor(p, null, null, colorSeqRef);
        pts.push(p);
        onPointsChanged();
        routePlannerStops.querySelector('input')?.focus();
      });
      emptyBox.appendChild(emptyPlus);
      routePlannerStops.appendChild(emptyBox);
    }

    pts.forEach((point, index) => {
      const item = document.createElement('li');
      item.className = `route-point-row route-${point.type}-row`;
      item.dataset.pointIndex = String(index);
      const color = assignPointColor(point, null, null, colorSeqRef);
      item.style.borderLeft = `4px solid ${color}`;
      item.style.background = `linear-gradient(90deg, ${color}26 0%, rgba(30, 41, 59, 0.6) 42px, #1e293b 100%)`;

      const suggestions = document.createElement('div');
      suggestions.className = 'route-point-suggestions';

      const input = document.createElement('input');
      input.type = 'search';
      input.setAttribute('role', 'searchbox');
      input.className = 'route-field';
      input.autocomplete = 'off';
      input.name = `route_stop_${index}`;
      input.value = point.place ? inlineRoutePlaceLabel(point.place) : (point._pendingQuery || '');
      input.placeholder = point.place ? 'Wpisz adres' : (index === 0 ? 'Wpisz miejsce startu' : 'Wpisz punkt trasy');
      setupRouteInputEvents(input, point, suggestions);
      item.appendChild(input);
      item.appendChild(suggestions);

      const dragHandle = document.createElement('button');
      dragHandle.type = 'button';
      dragHandle.className = 'route-drag-handle';
      dragHandle.setAttribute('aria-label', 'Przeciągnij, aby zmienić kolejność punktu');
      dragHandle.title = 'Przeciągnij, aby zmienić kolejność (lub użyj strzałek góra/dół)';
      dragHandle.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><circle cx="8" cy="5" r="2"/><circle cx="16" cy="5" r="2"/><circle cx="8" cy="12" r="2"/><circle cx="16" cy="12" r="2"/><circle cx="8" cy="19" r="2"/><circle cx="16" cy="19" r="2"/></svg>';
      item.appendChild(dragHandle);

      const remove = document.createElement('button');
      remove.type = 'button';
      remove.className = 'route-point-remove';
      remove.setAttribute('aria-label', 'Usuń punkt trasy');
      remove.innerHTML = '&times;';
      remove.addEventListener('click', () => {
        pts.splice(index, 1);
        normalizePointTypes(pts);
        if (pts.length === 0) colorSeqRef.value = 0;
        onPointsChanged();
        onScheduleRecalc();
      });
      item.appendChild(remove);
      routePlannerStops.appendChild(item);

      bindVerticalItemDrag({
        container: routePlannerStops,
        item,
        handle: dragHandle,
        itemSelector: '.route-point-row',
        handleSelector: '.route-drag-handle',
        scrollContainerSelector: '.route-planner-scroll-body',
        allowRowDrag: true,
        rowIgnoreSelector: 'input, button, .route-point-suggestions, .route-start-suggestion',
        prepareGhost: (orig, ghost) => {
          ghost.querySelector('.route-point-suggestions')?.remove();
          const oi = orig.querySelector('input');
          const gi = ghost.querySelector('input');
          if (oi && gi) gi.value = oi.value;
        },
        onReorder: reorderInlinePoints
      });

      const plus = document.createElement('button');
      plus.type = 'button';
      plus.className = 'route-insert-btn';
      plus.textContent = '+';
      plus.title = 'Dodaj punkt trasy';
      plus.addEventListener('click', () => {
        const newPoint = { type: 'stop', place: null };
        assignPointColor(newPoint, pts[index], pts[index + 1], colorSeqRef);
        pts.splice(index + 1, 0, newPoint);
        normalizePointTypes(pts);
        onPointsChanged();
        onScheduleRecalc();
        routePlannerStops.querySelector(`[data-point-index="${index + 1}"] input`)?.focus();
      });
      routePlannerStops.appendChild(plus);
    });

    onSyncGoogleOutput?.();
  }

  return { renderInlineRouteLists };
}
