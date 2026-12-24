import maplibregl from 'maplibre-gl';
import { apiUrl } from '../core/api.js';
import { getPhotonBbox, getPhotonSearchLimit, getPhotonUrl } from '../core/config.js';
import { events, EVENTS } from '../core/events.js';
import { formatCoord } from '../core/geo.js';
import { writeJSON } from '../core/storage.js';
import { parseGoogleMapsRouteUrl } from '../features/routing/google-maps-url.js';
import { promptAndSavePlace } from '../features/routing/saved-items-ui.jsx';

export function parsePhotonFeature(feature) {
  const properties = feature?.properties || {};
  const coordinates = feature?.geometry?.coordinates;
  if (!Array.isArray(coordinates) || coordinates.length < 2) return null;

  const addressParts = [
    properties.street && `${properties.street}${properties.housenumber ? ` ${properties.housenumber}` : ''}`,
    properties.city || properties.town || properties.village,
    properties.state,
    properties.country
  ].filter(Boolean);

  return {
    ...properties,
    name: properties.name || '',
    display_name: [properties.name, ...addressParts]
      .filter((value, index, values) => value && values.indexOf(value) === index)
      .join(', '),
    lon: coordinates[0],
    lat: coordinates[1],
    address: {
      road: properties.street,
      house_number: properties.housenumber,
      city: properties.city || properties.town || properties.village,
      state: properties.state,
      country: properties.country,
      postcode: properties.postcode
    }
  };
}

export function initSearchBar(map, { expandMenu, collapseMenu } = {}) {
  const searchInput = document.getElementById('search-input');
  const suggestionsBox = document.getElementById('search-suggestions');
  const btnSearchSubmit = document.getElementById('btn-search-submit');
  const menuEl = document.getElementById('menu');
  const btnToggleMenu = document.getElementById('btn-toggle-menu');
  const menuTitle = menuEl?.querySelector('.menu-header h3');
  const locationPanel = document.getElementById('location-details-panel');
  const defaultMenuTitle = menuTitle ? menuTitle.textContent : 'Sterowanie Warstwami';

  let searchTimeout = null;
  let searchAbortController = null;
  let searchRequestId = 0;
  let searchResults = [];
  let highlightedSearchIndex = -1;
  let searchCompleted = false;
  let searchMarker = null;
  let previousSearchCamera = null;

  async function fetchGeocodeFeatures(query, signal) {
    const limit = getPhotonSearchLimit();
    const bbox = getPhotonBbox();
    const bboxParam = bbox ? `&bbox=${encodeURIComponent(bbox)}` : '';
    const primaryUrl = `${getPhotonUrl()}/api/?q=${encodeURIComponent(query)}&limit=${limit}${bboxParam}`;
    try {
      const resp = await fetch(primaryUrl, { signal });
      if (resp.ok) {
        const data = await resp.json();
        if (Array.isArray(data.features) && data.features.length > 0) return data.features;
      }
    } catch (e) {
      if (e.name === 'AbortError') throw e;
    }

    const fallbackUrl = `${apiUrl('/api/geocode')}/api/?q=${encodeURIComponent(query)}&limit=${limit}${bboxParam}`;
    if (primaryUrl !== fallbackUrl) {
      try {
        const resp = await fetch(fallbackUrl, { signal });
        if (resp.ok) {
          const data = await resp.json();
          if (Array.isArray(data.features)) return data.features;
        }
      } catch (e) {
        if (e.name === 'AbortError') throw e;
      }
    }
    return [];
  }

  function updateHighlightedSearchResult() {
    if (!suggestionsBox) return;
    Array.from(suggestionsBox.children).forEach((item, index) => {
      item.classList.toggle('active', index === highlightedSearchIndex);
    });
  }

  function renderSearchResults(results) {
    if (!suggestionsBox) return;
    suggestionsBox.innerHTML = '';
    searchResults = results.slice(0, 6);
    highlightedSearchIndex = -1;

    searchResults.forEach((place, index) => {
      const div = document.createElement('div');
      div.className = 'suggestion-item';
      div.textContent = place.display_name;
      div.addEventListener('click', () => selectPlace(place));
      div.addEventListener('mouseenter', () => {
        highlightedSearchIndex = index;
        updateHighlightedSearchResult();
      });
      suggestionsBox.appendChild(div);
    });

    suggestionsBox.style.display = searchResults.length ? 'block' : 'none';
  }

  function displayPlaceDetails(place) {
    if (!place || !menuEl || !locationPanel) return;
    const addr = place.address || {};
    const street = addr.road || addr.street || addr.pedestrian;
    const streetAddress = street && `${street}${addr.house_number ? ` ${addr.house_number}` : ''}`;
    const locationName = streetAddress || place.name || place.display_name || 'Wybrana lokalizacja';
    const city = addr.city || addr.town || addr.village || addr.municipality;
    const details = [
      ['Miejscowość', city],
      ['Region', addr.state || addr.province],
      ['Państwo', addr.country],
      ['Kod pocztowy', addr.postcode],
      ['Szerokość', formatCoord(place.lat, true, 5)],
      ['Długość', formatCoord(place.lon, false, 5)],
      ['Typ obiektu', place.type || place.osm_value],
      ['OSM ID', place.osm_id]
    ].filter(([, value]) => {
      if (value === undefined || value === null || value === '' || value === '--') return false;
      return !/^(brak|nieznany|unknown|n\/a)$/i.test(String(value).trim());
    });

    menuEl.classList.add('location-details-active');
    if (menuTitle) menuTitle.textContent = locationName;
    if (btnToggleMenu) {
      btnToggleMenu.setAttribute('title', 'Zamknij szczegóły lokalizacji');
      btnToggleMenu.setAttribute('aria-label', 'Zamknij szczegóły lokalizacji');
    }

    locationPanel.innerHTML = '';
    const table = document.createElement('table');
    table.className = 'kv-table';
    details.forEach(([label, value]) => {
      const row = table.insertRow();
      row.insertCell().textContent = label;
      row.insertCell().textContent = String(value);
    });
    locationPanel.appendChild(table);

    const routeButton = document.createElement('button');
    routeButton.type = 'button';
    routeButton.className = 'route-action-btn';
    routeButton.textContent = 'Wyznacz trasę';
    routeButton.addEventListener('click', () => {
      writeJSON('nnaper-route-destination', place);
      menuEl.classList.add('route-planner-open');
      events.emit(EVENTS.ROUTE_DESTINATION_SELECTED, place);
    });
    locationPanel.appendChild(routeButton);

    const savePlaceButton = document.createElement('button');
    savePlaceButton.type = 'button';
    savePlaceButton.id = 'btn-search-save-place';
    savePlaceButton.className = 'route-action-btn saved-action-secondary-btn';
    savePlaceButton.textContent = 'Zapisz miejsce';
    savePlaceButton.addEventListener('click', () => {
      promptAndSavePlace({ ...place, name: locationName });
    });
    locationPanel.appendChild(savePlaceButton);

    expandMenu?.();
  }

  function closeLocationDetails(restoreCamera = false) {
    if (!menuEl) return;
    menuEl.classList.remove('location-details-active');
    if (menuTitle) menuTitle.textContent = defaultMenuTitle;
    if (locationPanel) locationPanel.innerHTML = '';

    if (searchMarker) {
      searchMarker.remove();
      searchMarker = null;
    }
    if (restoreCamera && previousSearchCamera && map) {
      map.easeTo(previousSearchCamera);
    }
    previousSearchCamera = null;
    if (searchInput) searchInput.value = '';
    searchCompleted = false;
    searchResults = [];
    if (suggestionsBox) {
      suggestionsBox.innerHTML = '';
      suggestionsBox.style.display = 'none';
    }
    collapseMenu?.();
  }

  function selectPlace(place) {
    if (!place) return;
    if (searchInput) searchInput.value = place.display_name || '';
    if (suggestionsBox) suggestionsBox.style.display = 'none';
    searchCompleted = true;

    const lon = parseFloat(place.lon);
    const lat = parseFloat(place.lat);

    if (map && Number.isFinite(lon) && Number.isFinite(lat)) {
      if (!previousSearchCamera) {
        previousSearchCamera = {
          center: map.getCenter().toArray(),
          zoom: map.getZoom(),
          bearing: map.getBearing(),
          pitch: map.getPitch(),
          duration: 1200
        };
      }
      map.flyTo({ center: [lon, lat], zoom: 16, duration: 1200 });
      if (searchMarker) {
        searchMarker.setLngLat([lon, lat]);
      } else {
        searchMarker = new maplibregl.Marker({ color: '#f59e0b' }).setLngLat([lon, lat]).addTo(map);
      }
    }
    displayPlaceDetails(place);
  }

  async function handleSearchSubmit() {
    if (!searchInput) return;
    const query = searchInput.value.trim();
    if (!query) {
      searchInput.focus();
      return;
    }

    const gmapsCoords = parseGoogleMapsRouteUrl(query);
    if (gmapsCoords.length >= 2) {
      searchInput.value = '';
      if (suggestionsBox) suggestionsBox.style.display = 'none';
      events.emit(EVENTS.ROUTE_LOAD_GOOGLE_URL, query);
      return;
    }

    if (searchResults.length > 0) {
      const chosenIndex = highlightedSearchIndex >= 0 ? highlightedSearchIndex : 0;
      selectPlace(searchResults[chosenIndex]);
      return;
    }

    try {
      if (btnSearchSubmit) btnSearchSubmit.style.opacity = '0.6';
      clearTimeout(searchTimeout);
      const abortCtrl = new AbortController();
      const timer = setTimeout(() => abortCtrl.abort(), 3500);
      const rawFeatures = await fetchGeocodeFeatures(query, abortCtrl.signal);
      clearTimeout(timer);
      const parsed = rawFeatures.map(parsePhotonFeature).filter(Boolean);
      if (parsed.length > 0) selectPlace(parsed[0]);
    } catch (err) {
      if (err.name !== 'AbortError') console.warn('Błąd wyszukiwania:', err);
    } finally {
      if (btnSearchSubmit) btnSearchSubmit.style.opacity = '1';
    }
  }

  if (searchInput && suggestionsBox) {
    searchInput.addEventListener('focus', () => {
      if (searchCompleted) {
        searchInput.select();
        searchCompleted = false;
      } else if (searchResults.length > 0 && searchInput.value.trim().length >= 1) {
        suggestionsBox.style.display = 'block';
      }
    });

    searchInput.addEventListener('keydown', (e) => {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        if (!searchResults.length) return;
        e.preventDefault();
        const dir = e.key === 'ArrowDown' ? 1 : -1;
        highlightedSearchIndex = (highlightedSearchIndex + dir + searchResults.length) % searchResults.length;
        updateHighlightedSearchResult();
        suggestionsBox.children[highlightedSearchIndex]?.scrollIntoView({ block: 'nearest' });
      } else if (e.key === 'Enter') {
        e.preventDefault();
        handleSearchSubmit();
      } else if (e.key === 'Escape') {
        suggestionsBox.style.display = 'none';
      }
    });

    searchInput.addEventListener('paste', (e) => {
      const text = (e.clipboardData || window.clipboardData)?.getData('text');
      if (text && parseGoogleMapsRouteUrl(text).length >= 2) {
        e.preventDefault();
        searchInput.value = '';
        suggestionsBox.style.display = 'none';
        events.emit(EVENTS.ROUTE_LOAD_GOOGLE_URL, text);
      }
    });

    searchInput.addEventListener('input', (e) => {
      clearTimeout(searchTimeout);
      const requestId = ++searchRequestId;
      if (searchAbortController) searchAbortController.abort();
      const query = e.target.value.trim();

      if (query.length < 1) {
        searchResults = [];
        highlightedSearchIndex = -1;
        suggestionsBox.style.display = 'none';
        suggestionsBox.innerHTML = '';
        return;
      }

      const gmapsCoords = parseGoogleMapsRouteUrl(query);
      if (gmapsCoords.length >= 2) {
        suggestionsBox.innerHTML = '';
        const div = document.createElement('div');
        div.className = 'suggestion-item suggestion-item-gmaps';
        div.textContent = `Wczytaj trasę z linku Google Maps (${gmapsCoords.length} punktów)`;
        div.addEventListener('click', () => {
          searchInput.value = '';
          suggestionsBox.style.display = 'none';
          events.emit(EVENTS.ROUTE_LOAD_GOOGLE_URL, query);
        });
        suggestionsBox.appendChild(div);
        suggestionsBox.style.display = 'block';
        return;
      }

      searchTimeout = setTimeout(async () => {
        try {
          const currentQuery = searchInput.value.trim();
          if (!currentQuery) return;
          searchAbortController = new AbortController();
          const abortTimer = setTimeout(() => searchAbortController.abort(), 3500);
          const rawFeatures = await fetchGeocodeFeatures(currentQuery, searchAbortController.signal);
          clearTimeout(abortTimer);
          if (requestId !== searchRequestId) return;

          const uniqueResults = new Map();
          rawFeatures.forEach((feature) => {
            const place = parsePhotonFeature(feature);
            if (place) {
              const key = `${place.osm_type || ''}/${place.osm_id || ''}/${place.lat}/${place.lon}`;
              uniqueResults.set(key, place);
            }
          });

          const results = [...uniqueResults.values()];
          if (results.length === 0) {
            searchResults = [];
            suggestionsBox.style.display = 'none';
            return;
          }
          renderSearchResults(results);
        } catch (err) {
          if (err.name !== 'AbortError') console.error('Błąd wyszukiwania miejsca:', err);
        }
      }, 250);
    });
  }

  btnSearchSubmit?.addEventListener('click', (e) => {
    e.preventDefault();
    handleSearchSubmit();
  });

  document.addEventListener('click', (e) => {
    if (!document.getElementById('search-container')?.contains(e.target)) {
      if (suggestionsBox) suggestionsBox.style.display = 'none';
      searchCompleted = Boolean(searchInput?.value.trim());
    }
  });

  events.on(EVENTS.PLACE_DETAILS_SHOW, displayPlaceDetails);
  events.on(EVENTS.PLACE_DETAILS_CLOSE, (restore) => closeLocationDetails(Boolean(restore)));

  return { displayPlaceDetails, closeLocationDetails, selectPlace };
}
