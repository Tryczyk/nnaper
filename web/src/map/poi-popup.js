import maplibregl from 'maplibre-gl';
import { apiFetch } from '../core/api.js';
import { escapeHtml, sanitizeHttpUrl } from '../core/dom.js';
import { events, EVENTS } from '../core/events.js';
import { formatLatLon } from '../core/geo.js';
import { writeJSON } from '../core/storage.js';
import { promptAndSavePlace } from '../features/routing/saved-items-ui.jsx';

const POI_LAYERS_ONLY = [
  'Punkty POI/Miejsca kultu',
  'Punkty POI/Gastronomia',
  'Punkty POI/Opieka zdrowotna',
  'Punkty POI/Sklepy i usługi',
  'Punkty POI/Kultura i rozrywka',
  'Punkty POI/Edukacja',
  'Punkty POI/Paliwo i ładowarki EV',
  'Punkty POI/Turystyka i noclegi',
  'Punkty POI/Pozostałe (OSM)'
];

const ENFORCEMENT_LAYERS = [
  'Infrastruktura drogowa/Fotoradary',
  'Infrastruktura drogowa/Odcinkowe pomiary prędkości',
  'Infrastruktura drogowa/Odcinkowe pomiary prędkości - znaki',
  'Infrastruktura drogowa/Kamery RedLight'
];

const INFRA_CATEGORIES = new Set([
  'speed_camera',
  'avg_speed_camera',
  'average_speed',
  'average_speed_point',
  'red_light',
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
  charging_station: 'Stacja ładowania EV',
  school: 'Szkoła',
  university: 'Uczelnia',
  college: 'Szkoła wyższa',
  kindergarten: 'Przedszkole',
  bank: 'Bank',
  atm: 'Bankomat',
  post_office: 'Poczta',
  hotel: 'Hotel',
  motel: 'Motel',
  hostel: 'Hostel',
  camp_site: 'Kemping',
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

  let popupRequestSeq = 0;
  events.on(EVENTS.MAP_POPUP_OPENED, (owner) => {
    if (owner !== 'poi') {
      popupRequestSeq++;
      clickPopup.remove();
    }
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

  function getActiveEnforcementLayers() {
    return ENFORCEMENT_LAYERS.filter((id) => {
      try {
        return map.getLayer(id) && map.getLayoutProperty(id, 'visibility') !== 'none';
      } catch {
        return false;
      }
    });
  }

  function buildEnforcementPopupDom(props, coords) {
    const cat = String(props.category || '');
    const catTitle =
      cat === 'red_light'
        ? 'Kamera RedLight (czerwone światło)'
        : cat === 'average_speed' || cat === 'average_speed_point'
          ? 'Odcinkowy pomiar prędkości (OPP)'
          : 'Fotoradar stacjonarny';
    const title = props.name || catTitle;

    const container = document.createElement('div');
    container.className = 'poi-click-card';

    const headerRow = document.createElement('div');
    headerRow.style.display = 'flex';
    headerRow.style.alignItems = 'center';
    headerRow.style.justifyContent = 'space-between';
    headerRow.style.gap = '10px';
    headerRow.style.paddingRight = '16px';

    const catEl = document.createElement('div');
    catEl.className = 'poi-click-cat';
    catEl.textContent = catTitle;
    headerRow.appendChild(catEl);

    if (props.maxspeed) {
      const limitNum = String(props.maxspeed).replace(/[^\d]/g, '');
      if (limitNum) {
        const badge = document.createElement('span');
        badge.className = limitNum.length >= 3
          ? 'speed-limit-badge speed-limit-badge--3digit'
          : 'speed-limit-badge';
        badge.textContent = limitNum;
        badge.title = `Ograniczenie prędkości: ${limitNum} km/h`;
        headerRow.appendChild(badge);
      }
    }
    container.appendChild(headerRow);

    const titleEl = document.createElement('div');
    titleEl.className = 'poi-click-title';
    titleEl.textContent = title;
    container.appendChild(titleEl);

    const rows = [];
    if (props.road_ref) rows.push(['Droga', props.road_ref]);
    if (props.locality) rows.push(['Miejscowość', props.locality]);
    if (props.maxspeed) rows.push(['Limit prędkości', `${String(props.maxspeed).replace(/[^\d]/g, '') || props.maxspeed} km/h`]);
    if (props.direction) rows.push(['Kierunek', props.direction]);
    if (props.device_model) rows.push(['Urządzenie', props.device_model]);
    rows.push(['Źródło', props.source || 'CANARD / OSM']);
    rows.push(['Współrzędne', formatLatLon(coords[1], coords[0], 5)]);

    const table = document.createElement('table');
    table.className = 'poi-click-table';
    for (const [k, v] of rows) {
      const tr = table.insertRow();
      const tdKey = tr.insertCell();
      tdKey.className = 'poi-click-key';
      tdKey.textContent = `${k}:`;
      const tdVal = tr.insertCell();
      tdVal.className = 'poi-click-val';
      tdVal.textContent = String(v);
    }
    container.appendChild(table);
    return container;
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
    if (e._nnaperPopupHandled) return;
    const routePlanner = document.getElementById('route-planner-panel');
    if (routePlanner && routePlanner.classList.contains('active')) return;
    if (document.body.classList.contains('playback-mode')) return;
    if (document.body.classList.contains('measure-mode')) return;
    if (isStyleStudioOpen?.()) return;

    const activeEnforcement = getActiveEnforcementLayers();
    if (activeEnforcement.length > 0) {
      const eBbox = [[e.point.x - 8, e.point.y - 8], [e.point.x + 8, e.point.y + 8]];
      const enfFeatures = map.queryRenderedFeatures(eBbox, { layers: activeEnforcement });
      if (enfFeatures && enfFeatures.length > 0) {
        const ef = enfFeatures[0];
        const eCoords = ef.geometry?.type === 'Point' ? ef.geometry.coordinates : [e.lngLat.lng, e.lngLat.lat];
        e._nnaperPopupHandled = true;
        popupRequestSeq++;
        events.emit(EVENTS.MAP_POPUP_OPENED, 'poi');
        hoverPopup.remove();
        clickPopup.setLngLat(eCoords).setDOMContent(buildEnforcementPopupDom(ef.properties || {}, eCoords)).addTo(map);
        return;
      }
    }

    const activeLayers = getActivePoiLayers();
    if (activeLayers.length === 0) return;

    const bbox = [[e.point.x - 6, e.point.y - 6], [e.point.x + 6, e.point.y + 6]];
    const features = map.queryRenderedFeatures(bbox, { layers: activeLayers });
    if (!features || features.length === 0) return;

    const f = features[0];
    const props = f.properties || {};
    const coords = f.geometry?.type === 'Point' ? f.geometry.coordinates : [e.lngLat.lng, e.lngLat.lat];

    e._nnaperPopupHandled = true;
    const mySeq = ++popupRequestSeq;
    events.emit(EVENTS.MAP_POPUP_OPENED, 'poi');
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

      const btnSavePoi = document.createElement('button');
      btnSavePoi.type = 'button';
      btnSavePoi.id = 'btn-poi-save-place';
      btnSavePoi.className = 'route-action-btn poi-save-btn';
      btnSavePoi.textContent = 'Zapisz';
      btnSavePoi.addEventListener('click', () => {
        promptAndSavePlace({
          name,
          display_name: details.address || name,
          lat: coords[1],
          lon: coords[0]
        });
      });
      btnWrap.appendChild(btnSavePoi);

      container.appendChild(catEl);
      container.appendChild(titleEl);
      container.appendChild(table);
      container.appendChild(btnWrap);

      if (mySeq !== popupRequestSeq) return;
      clickPopup.setLngLat(coords).setDOMContent(container).addTo(map);
    } catch {
      if (mySeq !== popupRequestSeq) return;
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
