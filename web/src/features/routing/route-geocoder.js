import { apiUrl } from '../../core/api.js';
import { getPhotonBbox, getPhotonSearchLimit, getPhotonUrl } from '../../core/config.js';
import { createBoundedMap } from '../../core/geo.js';
import { inlineRoutePlaceLabel } from './route-geometry.js';

export function createRouteGeocoder({ getPoints, routePlannerStops } = {}) {
  const searchCache = createBoundedMap(200);
  const reverseGeocodeCache = createBoundedMap(200);

  async function fetchInlineGeocodeFeatures(query, signal) {
    if (searchCache.has(query)) return searchCache.get(query);
    const limit = getPhotonSearchLimit();
    const bbox = getPhotonBbox();
    const bboxParam = bbox ? `&bbox=${encodeURIComponent(bbox)}` : '';
    const primaryUrl = `${getPhotonUrl()}/api/?q=${encodeURIComponent(query)}&limit=${limit}${bboxParam}`;
    let response;
    try {
      response = await fetch(primaryUrl, { signal });
    } catch (err) {
      if (err.name === 'AbortError') throw err;
      const localUrl = `${apiUrl('/api/geocode')}/api/?q=${encodeURIComponent(query)}&limit=${limit}${bboxParam}`;
      if (primaryUrl !== localUrl) response = await fetch(localUrl, { signal });
      else throw err;
    }
    if (!response?.ok) throw new Error(`Geocoder returned ${response ? response.status : 'error'}`);
    const data = await response.json();
    const features = Array.isArray(data.features) ? data.features : [];
    searchCache.set(query, features);
    return features;
  }

  async function fetchReverseGeocode(place, timeoutMs = 3000) {
    if (!place || !Number.isFinite(Number(place.lon)) || !Number.isFinite(Number(place.lat))) return null;
    const cacheKey = `${Number(place.lat).toFixed(4)},${Number(place.lon).toFixed(4)}`;
    if (reverseGeocodeCache.has(cacheKey)) return reverseGeocodeCache.get(cacheKey);

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    try {
      const response = await fetch(
        `${getPhotonUrl()}/reverse?lon=${encodeURIComponent(place.lon)}&lat=${encodeURIComponent(place.lat)}`,
        { signal: controller.signal }
      );
      clearTimeout(timer);
      if (!response.ok) return null;
      const data = await response.json();
      const props = data.features?.[0]?.properties;
      if (props) {
        const label = inlineRoutePlaceLabel(props);
        const updated = {
          ...place,
          ...props,
          display_name: label,
          name: label,
          address: {
            road: props.street,
            house_number: props.housenumber,
            city: props.city || props.town || props.village,
            state: props.state,
            country: props.country,
            postcode: props.postcode
          }
        };
        reverseGeocodeCache.set(cacheKey, updated);
        return updated;
      }
    } catch {
      clearTimeout(timer);
    }
    return null;
  }

  async function reverseGeocodeInlinePoint(pointObj) {
    if (!pointObj?.place) return;
    const place = pointObj.place;
    try {
      const updated = await fetchReverseGeocode(place, 3000);
      if (updated) Object.assign(place, updated);
      else if (!place.display_name || place.display_name === 'Pobieranie adresu...') {
        place.display_name = `${Number(place.lat).toFixed(5)}, ${Number(place.lon).toFixed(5)}`;
        place.name = place.display_name;
      }
    } catch {
      place.display_name = `${Number(place.lat).toFixed(5)}, ${Number(place.lon).toFixed(5)}`;
      place.name = place.display_name;
    }

    const points = typeof getPoints === 'function' ? getPoints() : [];
    const idx = points.indexOf(pointObj);
    if (idx !== -1 && routePlannerStops) {
      const input = routePlannerStops.querySelector(`[data-point-index="${idx}"] input.route-field`);
      if (input && document.activeElement !== input) {
        input.value = inlineRoutePlaceLabel(place);
      }
    }
  }

  return {
    fetchInlineGeocodeFeatures,
    fetchReverseGeocode,
    reverseGeocodeInlinePoint
  };
}
