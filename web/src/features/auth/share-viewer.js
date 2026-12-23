import { apiJson } from '../../core/api.js';

const SHARE_SOURCE_ID = 'shared-track-src';
const SHARE_LAYER_ID = 'shared-track-line';

export function extractShareToken(search = '') {
  if (!search) return '';
  const params = new URLSearchParams(search.startsWith('?') ? search : `?${search}`);
  const val = params.get('share');
  return val ? val.trim() : '';
}

export function buildShareGeoJson(segments) {
  const list = Array.isArray(segments) ? segments : [];
  const features = list
    .filter((seg) => Array.isArray(seg) && seg.length >= 2)
    .map((seg, idx) => ({
      type: 'Feature',
      properties: { segment: idx },
      geometry: {
        type: 'LineString',
        coordinates: seg
      }
    }));
  return {
    type: 'FeatureCollection',
    features
  };
}

function renderBanner(data, onClose) {
  let banner = document.getElementById('share-viewer-banner');
  if (!banner) {
    banner = document.createElement('div');
    banner.id = 'share-viewer-banner';
    banner.className = 'share-viewer-banner';
    document.body.appendChild(banner);
  }
  banner.innerHTML = '';

  const title = document.createElement('div');
  title.className = 'share-viewer-title';
  title.textContent = data.error
    ? `Link udostępniania niedostępny: ${data.error}`
    : (data.label || 'Udostępniony ślad NNAPER');

  const meta = document.createElement('div');
  meta.className = 'share-viewer-meta';
  if (!data.error) {
    const parts = [];
    if (Number.isFinite(data.distance_km)) parts.push(`Dystans: ${data.distance_km.toFixed(1)} km`);
    if (Number.isFinite(data.points_count)) parts.push(`Punkty: ${data.points_count}`);
    if (data.truncated) parts.push('Pokazano tylko początek śladu (limit punktów)');
    if (data.redacted_count > 0) parts.push(`Ukryte strefy prywatności: ${data.redacted_count}`);
    if (data.discovery && Number.isFinite(data.discovery.coverage_pct)) {
      parts.push(`Odkrycie: ${data.discovery.coverage_pct.toFixed(2)}%`);
    }
    meta.textContent = parts.join(' · ') || 'Tryb tylko do odczytu';
  }

  const closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'share-viewer-close-btn';
  closeBtn.textContent = 'Zamknij podgląd';
  closeBtn.addEventListener('click', onClose);

  banner.append(title, meta, closeBtn);
  return banner;
}

export function initShareViewer(map, { search } = {}) {
  const rawSearch = typeof search === 'string'
    ? search
    : (typeof window !== 'undefined' ? window.location.search : '');
  const token = extractShareToken(rawSearch);
  if (!token) return null;

  let closed = false;
  const cleanup = () => {
    closed = true;
    document.getElementById('share-viewer-banner')?.remove();
    if (map) {
      if (map.getLayer?.(SHARE_LAYER_ID)) map.removeLayer(SHARE_LAYER_ID);
      if (map.getSource?.(SHARE_SOURCE_ID)) map.removeSource(SHARE_SOURCE_ID);
    }
    if (typeof window !== 'undefined' && window.history?.replaceState) {
      const url = new URL(window.location.href);
      url.searchParams.delete('share');
      window.history.replaceState({}, '', url.pathname + url.search + url.hash);
    }
  };

  const renderOnMap = (payload) => {
    if (closed || !map) return;
    const fc = buildShareGeoJson(payload.segments);
    const applyLayer = () => {
      if (closed) return;
      if (!map.getSource(SHARE_SOURCE_ID)) {
        map.addSource(SHARE_SOURCE_ID, { type: 'geojson', data: fc });
      } else {
        map.getSource(SHARE_SOURCE_ID).setData(fc);
      }
      if (!map.getLayer(SHARE_LAYER_ID)) {
        map.addLayer({
          id: SHARE_LAYER_ID,
          type: 'line',
          source: SHARE_SOURCE_ID,
          layout: { 'line-cap': 'round', 'line-join': 'round' },
          paint: {
            'line-color': '#38bdf8',
            'line-width': 4,
            'line-opacity': 0.92
          }
        });
      }
      if (Array.isArray(payload.bbox) && payload.bbox.length === 4) {
        map.fitBounds(
          [
            [payload.bbox[0], payload.bbox[1]],
            [payload.bbox[2], payload.bbox[3]]
          ],
          { padding: 50, maxZoom: 15, duration: 700 }
        );
      }
    };

    if (map.isStyleLoaded?.()) applyLayer();
    else map.once?.('load', applyLayer);
  };

  apiJson(`/api/public/share/${encodeURIComponent(token)}`, { skipAuthEvent: true })
    .then((payload) => {
      if (closed) return;
      renderBanner(payload, cleanup);
      renderOnMap(payload);
    })
    .catch((err) => {
      if (closed) return;
      renderBanner({ error: err.message || 'link wygasł lub został unieważniony' }, cleanup);
    });

  return { token, cleanup };
}
