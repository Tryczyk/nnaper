import maplibregl from 'maplibre-gl';
import { apiFetch } from '../core/api.js';
import { escapeHtml, sanitizeHttpUrl } from '../core/dom.js';
import { events, EVENTS } from '../core/events.js';
import { formatLatLon } from '../core/geo.js';
import { writeJSON } from '../core/storage.js';

const POI_LAYERS_ONLY = [
  'Punkty POI/Miejsca kultu',
  'Punkty POI/Gastronomia',
  'Punkty POI/Opieka zdrowotna',
  'Punkty POI/Sklepy i usługi'
];

const INFRA_CATEGORIES = new Set([
  'speed_camera',
  'avg_speed_camera',
  'speed_bump',
  'crossing',
  'traffic_signals'
]);

const CATEGORY_PL_LABELS = {
  restaurant: 'Gastronomia',
  fast_food: 'Gastronomia',
  cafe: 'Kawiarnia',
  bar: 'Gastronomia',
  pub: 'Gastronomia',
  food_court: 'Gastronomia',
  ice_cream: 'Lodziarnia',
  culture: 'Kultura i turystyka',
  place_of_worship: 'Miejsce kultu',
  museum: 'Muzeum',
  theatre: 'Teatr',
  cinema: 'Kino',
  arts_centre: 'Centrum kultury',
  library: 'Biblioteka',
  attraction: 'Atrakcja',
  viewpoint: 'Punkt widokowy',
  memorial: 'Pomnik / Miejsce pamięci',
  monument: 'Pomnik',
  castle: 'Zamek',
  health: 'Opieka zdrowotna',
  hospital: 'Szpital',
  clinic: 'Przychodnia',
  doctors: 'Gabinet lekarski',
  dentist: 'Stomatolog',
  pharmacy: 'Apteka',
  veterinary: 'Weterynarz',
  shop: 'Sklep i usługi',
  supermarket: 'Supermarket',
  convenience: 'Sklep spożywczy',
  bakery: 'Piekarnia',
  butcher: 'Sklep mięsny',
  clothes: 'Sklep odzieżowy',
  mall: 'Centrum handlowe',
  marketplace: 'Targowisko',
  hairdresser: 'Fryzjer',
  beauty: 'Salon kosmetyczny',
  car_repair: 'Warsztat samochodowy',
  car_wash: 'Myjnia',
  fuel: 'Stacja paliw',
  bank: 'Bank',
  atm: 'Bankomat',
  post_office: 'Poczta',
  hotel: 'Hotel',
  guest_house: 'Pensjonat'
};

function getPoiCategoryLabel(props, layerId) {
  if (!props) return 'Punkt użyteczności';
  const rawKey = String(props.subcategory || props.subclass || props.category || props.class || props.type || '').toLowerCase();
  if (CATEGORY_PL_LABELS[rawKey]) return CATEGORY_PL_LABELS[rawKey];
  if (layerId) {
    if (layerId.includes('Gastronomia')) return 'Gastronomia';
    if (layerId.includes('Miejsca kultu')) return 'Miejsce kultu';
    if (layerId.includes('Opieka zdrowotna')) return 'Opieka zdrowotna';
    if (layerId.includes('Sklepy i usługi')) return 'Sklep i usługi';
  }
  return 'Punkt użyteczności';
}

export function initPoiInspector(map, { isStyleStudioOpen } = {}) {
  if (!map) return;

  const hoverPopup = new maplibregl.Popup({
    closeButton: false,
    closeOnClick: false,
    offset: 10,
    className: 'nnaper-poi-hover-popup'
  });

  const clickPopup = new maplibregl.Popup({
    closeButton: true,
    closeOnClick: true,
    maxWidth: '320px',
    offset: 12,
    className: 'nnaper-poi-click-popup'
  });

  function getActivePoiLayers() {
    return POI_LAYERS_ONLY.filter((id) => {
      try {
        return map.getLayer(id) && map.getLayoutProperty(id, 'visibility') !== 'none';
      } catch {
        return false;
      }
    });
  }

  let rafPending = false;
  let lastMouseEvent = null;

  function processHover() {
    rafPending = false;
    const e = lastMouseEvent;
    if (!e) return;

    const activeLayers = getActivePoiLayers();
    if (activeLayers.length === 0) {
      hoverPopup.remove();
      return;
    }

    const bbox = [[e.point.x - 5, e.point.y - 5], [e.point.x + 5, e.point.y + 5]];
    const features = map.queryRenderedFeatures(bbox, { layers: activeLayers });
    if (!features || features.length === 0) {
      hoverPopup.remove();
      return;
    }

    const f = features[0];
    const props = f.properties || {};
    const catLabel = getPoiCategoryLabel(props, f.layer?.id);
    const title = props.name || props['name:pl'] || catLabel;
    const hoursHtml = props.opening_hours
      ? `<div class="poi-hover-hours">Godziny: ${escapeHtml(props.opening_hours)}</div>`
      : '';

    hoverPopup
      .setLngLat(e.lngLat)
      .setHTML(`
        <div class="poi-hover-card">
          <strong class="poi-hover-title">${escapeHtml(title)}</strong>
          ${title !== catLabel ? `<div class="poi-hover-cat">${escapeHtml(catLabel)}</div>` : ''}
          ${hoursHtml}
        </div>
      `)
      .addTo(map);
  }

  map.on('mousemove', (e) => {
    lastMouseEvent = e;
    if (!rafPending) {
      rafPending = true;
      requestAnimationFrame(processHover);
    }
  });

  map.on('click', async (e) => {
    const routePlanner = document.getElementById('route-planner-panel');
    if (routePlanner && routePlanner.classList.contains('active')) return;
    if (document.body.classList.contains('playback-mode')) return;
    if (isStyleStudioOpen?.()) return;

    const activeLayers = getActivePoiLayers();
    if (activeLayers.length === 0) return;

    const bbox = [[e.point.x - 6, e.point.y - 6], [e.point.x + 6, e.point.y + 6]];
    const features = map.queryRenderedFeatures(bbox, { layers: activeLayers });
    if (!features || features.length === 0) return;

    const f = features[0];
    const props = f.properties || {};
    const coords = f.geometry?.type === 'Point' ? f.geometry.coordinates : [e.lngLat.lng, e.lngLat.lat];

    hoverPopup.remove();

    try {
      const q = new URLSearchParams({
        lat: String(coords[1]),
        lon: String(coords[0])
      });
      if (props.id) q.set('id', String(props.id));
      if (props.subclass) q.set('subclass', String(props.subclass));
      if (props.name) q.set('name', String(props.name));

      let details = props;
      const res = await apiFetch(`/api/poi/details?${q.toString()}`, { skipAuthEvent: true });
      if (res.ok) {
        const fetched = await res.json();
        if (fetched && !INFRA_CATEGORIES.has(fetched.category)) {
          details = { ...props, ...fetched };
        }
      }

      const catLabel = getPoiCategoryLabel(details, f.layer?.id);
      const name = details.name || props.name || catLabel;
      const rows = [];
      if (details.opening_hours) rows.push({ label: 'Godziny otwarcia', text: details.opening_hours });
      if (details.address) rows.push({ label: 'Adres', text: details.address });
      if (details.phone) rows.push({ label: 'Telefon', text: details.phone });
      if (details.website) {
        const safeUrl = sanitizeHttpUrl(details.website);
        if (safeUrl) rows.push({ label: 'Strona WWW', href: safeUrl, text: details.website });
      }
      if (details.cuisine) rows.push({ label: 'Kuchnia', text: details.cuisine });
      if (details.operator) rows.push({ label: 'Operator', text: details.operator });
      const tags = details.tags || {};
      if (tags.denomination || tags.religion) {
        rows.push({ label: 'Wyznanie', text: [tags.religion, tags.denomination].filter(Boolean).join(' / ') });
      }
      if (tags.wheelchair) rows.push({ label: 'Dostępność', text: tags.wheelchair });
      rows.push({ label: 'Współrzędne', text: formatLatLon(coords[1], coords[0], 5) });

      const container = document.createElement('div');
      container.className = 'poi-click-card';

      const catEl = document.createElement('div');
      catEl.className = 'poi-click-cat';
      catEl.textContent = catLabel;

      const titleEl = document.createElement('div');
      titleEl.className = 'poi-click-title';
      titleEl.textContent = name;

      const table = document.createElement('table');
      table.className = 'poi-click-table';
      for (const r of rows) {
        const tr = table.insertRow();
        const tdKey = tr.insertCell();
        tdKey.className = 'poi-click-key';
        tdKey.textContent = `${r.label}:`;

        const tdVal = tr.insertCell();
        tdVal.className = 'poi-click-val';
        if (r.href) {
          const a = document.createElement('a');
          a.href = r.href;
          a.target = '_blank';
          a.rel = 'noopener noreferrer';
          a.className = 'poi-click-link';
          a.textContent = r.text;
          tdVal.appendChild(a);
        } else {
          tdVal.textContent = String(r.text);
        }
      }

      const btnWrap = document.createElement('div');
      btnWrap.className = 'poi-click-actions';
      const btnRoute = document.createElement('button');
      btnRoute.type = 'button';
      btnRoute.id = 'btn-poi-route-to';
      btnRoute.className = 'route-action-btn poi-route-btn';
      btnRoute.textContent = 'Wyznacz trasę tutaj';
      btnRoute.addEventListener('click', () => {
        const place = { name, display_name: name, lat: coords[1], lon: coords[0] };
        writeJSON('nnaper-route-destination', place);
        events.emit(EVENTS.ROUTE_DESTINATION_SELECTED, place);
        clickPopup.remove();
      });
      btnWrap.appendChild(btnRoute);

      container.appendChild(catEl);
      container.appendChild(titleEl);
      container.appendChild(table);
      container.appendChild(btnWrap);

      clickPopup.setLngLat(coords).setDOMContent(container).addTo(map);
    } catch {
      const catLabel = getPoiCategoryLabel(props, f.layer?.id);
      const fallback = document.createElement('div');
      fallback.className = 'poi-hover-card';
      const strong = document.createElement('strong');
      strong.textContent = props.name || catLabel;
      const sub = document.createElement('div');
      sub.className = 'poi-hover-cat';
      sub.textContent = catLabel;
      fallback.appendChild(strong);
      fallback.appendChild(sub);
      clickPopup.setLngLat(coords).setDOMContent(fallback).addTo(map);
    }
  });
}
