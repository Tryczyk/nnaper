import { apiUrl } from '../../core/api.js';
import { sanitizeHttpUrl } from '../../core/dom.js';
import { formatLatLon } from '../../core/geo.js';
import {
  formatAgePL,
  formatAltitude,
  formatHeading,
  formatSpeedWithKnots,
  formatVerticalRate,
  translateAISNavStatusPL,
  translateAISShipTypePL
} from './live-helpers.js';

export function buildLiveTable(rows) {
  const table = document.createElement('table');
  table.className = 'poi-click-table';
  for (const [k, v] of rows) {
    if (v === undefined || v === null || v === '') continue;
    const tr = table.insertRow();
    const tdKey = tr.insertCell();
    tdKey.className = 'poi-click-key';
    tdKey.textContent = `${k}:`;
    const tdVal = tr.insertCell();
    tdVal.className = 'poi-click-val';
    if (typeof v === 'object' && v.href) {
      const a = document.createElement('a');
      a.href = v.href;
      a.target = '_blank';
      a.rel = 'noopener noreferrer';
      a.className = 'poi-click-link';
      a.textContent = v.text || v.href;
      tdVal.appendChild(a);
    } else {
      tdVal.textContent = String(v);
    }
  }
  return table;
}

function buildFlightRouteBanner(route) {
  if (!route || (!route.origin && !route.destination)) return null;
  const wrap = document.createElement('div');
  wrap.className = 'flight-route-banner';

  const mkApt = (apt, cls) => {
    const col = document.createElement('div');
    col.className = `flight-route-apt ${cls}`;
    const code = document.createElement('span');
    code.className = 'flight-route-code';
    code.textContent = apt?.iata || apt?.icao || '---';
    const city = document.createElement('span');
    city.className = 'flight-route-city';
    city.textContent = apt?.municipality || apt?.name || '';
    city.title = apt?.name || '';
    col.append(code, city);
    return col;
  };

  const arrow = document.createElement('span');
  arrow.className = 'flight-route-arrow';
  arrow.textContent = '✈';

  wrap.append(mkApt(route.origin, 'origin'), arrow, mkApt(route.destination, 'dest'));
  return wrap;
}

export function buildAircraftPopup(props, coords, hooks) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = 'Samolot na żywo (ADS-B)';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  const callsign = String(props.callsign || '').trim();
  const icao24 = String(props.icao24 || props.icao || '').replace(/^~/, '').trim().toLowerCase();
  title.textContent = callsign || icao24.toUpperCase() || 'Statek powietrzny';

  const dynamicSlot = document.createElement('div');
  dynamicSlot.className = 'flight-dynamic-slot';

  const makeTable = (extra = {}) => buildLiveTable([
    ['Linia lotnicza', extra.airline],
    ['Rejestracja', extra.registration || props.registration],
    ['Typ maszyny', extra.aircraftType || props.aircraft_type],
    ['Właściciel', extra.owner],
    ['ICAO24', icao24 ? icao24.toUpperCase() : ''],
    ['Wysokość', formatAltitude(props.altitude_m, props.altitude_ft, props.on_ground)],
    ['Prędkość', formatSpeedWithKnots(props.speed_kmh, props.speed_kt)],
    ['Prędkość pionowa', formatVerticalRate(props.vertical_rate_fpm)],
    ['Kurs', formatHeading(props.heading)],
    ['Squawk', props.squawk],
    ['Pozycja', formatLatLon(coords[1], coords[0], 4)],
    ['Źródło', props.source || 'ADS-B']
  ]);

  let tableEl = makeTable();
  const trackBtn = document.createElement('button');
  trackBtn.type = 'button';
  trackBtn.className = 'live-ship-track-btn';
  const isShown = hooks.getActiveFlightTrackKey() === (icao24 || callsign);
  trackBtn.textContent = isShown ? 'Ukryj trasę i ślad lotu' : 'Pokaż trasę i ślad lotu';
  if (isShown) trackBtn.classList.add('active');

  let cachedDetail = null;
  let detailPromise = null;
  const loadDetail = (forceFresh = false) => {
    if (!forceFresh && cachedDetail) return Promise.resolve(cachedDetail);
    if (!forceFresh && detailPromise) return detailPromise;
    detailPromise = hooks.fetchAircraftDetail(icao24, callsign, coords, props.heading)
      .then((detail) => {
        if (detail) cachedDetail = detail;
        return detail;
      })
      .catch(() => null);
    return detailPromise;
  };
  const applyDetailToUI = (detail) => {
    cachedDetail = detail;
    dynamicSlot.innerHTML = '';
    if (detail?.aircraft?.photo_proxy_url) {
      const pWrap = document.createElement('div');
      pWrap.className = 'flight-photo-wrap';
      const img = document.createElement('img');
      img.className = 'flight-photo-img';
      img.alt = callsign || icao24;
      img.src = apiUrl(detail.aircraft.photo_proxy_url);
      img.onerror = () => pWrap.remove();
      pWrap.appendChild(img);
      dynamicSlot.appendChild(pWrap);
    }
    const banner = buildFlightRouteBanner(detail?.route);
    if (banner) dynamicSlot.appendChild(banner);

    const ac = detail?.aircraft || {};
    const acTypeStr = [ac.manufacturer, ac.type || ac.icao_type].filter(Boolean).join(' ');
    const nextTable = makeTable({
      airline: detail?.route?.airline,
      registration: ac.registration,
      aircraftType: acTypeStr,
      owner: ac.owner
    });
    tableEl.replaceWith(nextTable);
    tableEl = nextTable;
  };

  trackBtn.addEventListener('click', async () => {
    const key = icao24 || callsign;
    if (hooks.getActiveFlightTrackKey() === key) {
      hooks.clearFlightTrack();
      trackBtn.classList.remove('active');
      trackBtn.textContent = 'Pokaż trasę i ślad lotu';
      return;
    }
    trackBtn.disabled = true;
    trackBtn.textContent = 'Ładowanie trasy i śladu...';
    try {
      const hasTrackOrRoute = Boolean(cachedDetail?.has_route || cachedDetail?.has_live_path);
      const detail = await loadDetail(!hasTrackOrRoute && cachedDetail !== null);
      if (detail) {
        applyDetailToUI(detail);
        const drawn = hooks.showFlightTrack(key, detail);
        if (drawn) {
          trackBtn.classList.add('active');
          trackBtn.textContent = 'Ukryj trasę i ślad lotu';
        } else {
          trackBtn.textContent = 'Brak zapisanej trasy dla tego lotu';
        }
      } else {
        trackBtn.textContent = 'Brak danych trasy';
      }
    } finally {
      trackBtn.disabled = false;
    }
  });

  box.append(cat, title, dynamicSlot, tableEl, trackBtn);

  // Enrich asynchronously (route Origin -> Dest + photo + real flown path preview)
  if (icao24 || callsign) {
    loadDetail().then((detail) => {
      if (detail) applyDetailToUI(detail);
    }).catch(() => {});
  }
  return box;
}

export function buildShipPopup(props, coords, hooks) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = 'Statek na żywo (AIS)';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  const mmsi = props.mmsi ? String(props.mmsi) : '';
  title.textContent = props.name || (mmsi ? `Statek MMSI ${mmsi}` : 'Jednostka morska');

  let currentShipData = { ...props };
  const buildShipRows = (p) => {
    const typeLabel = p.ship_type_label || translateAISShipTypePL(p.ship_type ?? p.type);
    const navLabel = p.nav_status_label || translateAISNavStatusPL(p.nav_status);
    const sogKt = p.sog_kt ?? p.sog;
    const speedKmh = p.speed_kmh ?? (Number.isFinite(Number(sogKt)) ? Number(sogKt) * 1.852 : null);
    const headingVal = Number.isFinite(Number(p.heading)) && Number(p.heading) <= 360
      ? p.heading
      : (p.cog ?? p.course);
    const destText = p.destination_port
      ? `${p.destination || p.destination_port.name} (${p.destination_port.country})`
      : p.destination;
    return [
      ['Typ', typeLabel],
      ['MMSI', p.mmsi],
      ['IMO', p.imo > 0 ? p.imo : ''],
      ['Znak wywoławczy', p.callsign],
      ['Bandera', p.flag],
      ['Prędkość (SOG)', Number.isFinite(Number(sogKt)) ? formatSpeedWithKnots(speedKmh, sogKt) : ''],
      ['Kurs / COG', formatHeading(headingVal)],
      ['Status', navLabel],
      ['Port docelowy', destText],
      ['ETA', p.eta],
      ['Zanurzenie', Number(p.draught_m) > 0 ? `${p.draught_m} m` : ''],
      ['Wymiary', Number(p.length_m) > 0 && Number(p.beam_m) > 0 ? `${p.length_m} × ${p.beam_m} m` : ''],
      ['Ostatni sygnał', Number.isFinite(Number(p.age)) ? formatAgePL(p.age) : ''],
      ['Pozycja', formatLatLon(coords[1], coords[0], 4)],
      ['Źródło', p.source || 'Open Waters AIS']
    ];
  };

  let tableEl = buildLiveTable(buildShipRows(props));
  box.append(cat, title, tableEl);

  if (mmsi) {
    const trackBtn = document.createElement('button');
    trackBtn.type = 'button';
    trackBtn.className = 'live-ship-track-btn';
    const isActive = hooks.getActiveShipTrackMmsi() === mmsi;
    trackBtn.textContent = isActive ? 'Ukryj ślad rejsu i kurs' : 'Pokaż ślad rejsu (24h) i kurs';
    if (isActive) trackBtn.classList.add('active');

    trackBtn.addEventListener('click', async () => {
      if (hooks.getActiveShipTrackMmsi() === mmsi) {
        hooks.clearShipTrack();
        trackBtn.classList.remove('active');
        trackBtn.textContent = 'Pokaż ślad rejsu (24h) i kurs';
        return;
      }
      trackBtn.disabled = true;
      trackBtn.textContent = 'Pobieranie śladu AIS...';
      try {
        const res = await fetch(apiUrl(`/api/live/ships/vessel/${encodeURIComponent(mmsi)}/track`), {
          credentials: 'same-origin'
        });
        const trackJson = res.ok ? await res.json() : null;
        const drawn = hooks.showShipTrack(mmsi, trackJson, currentShipData);
        if (drawn) {
          trackBtn.classList.add('active');
          trackBtn.textContent = 'Ukryj ślad rejsu i kurs';
        } else {
          trackBtn.textContent = 'Brak zapisanego śladu i portu docelowego';
        }
      } catch {
        trackBtn.textContent = 'Błąd pobierania śladu';
      } finally {
        trackBtn.disabled = false;
      }
    });
    box.appendChild(trackBtn);

    hooks.fetchShipDetail(mmsi, coords).then((detail) => {
      if (!detail || typeof detail !== 'object') return;
      currentShipData = { ...props, ...detail };
      if (detail.name) title.textContent = detail.name;
      const nextTable = buildLiveTable(buildShipRows(currentShipData));
      tableEl.replaceWith(nextTable);
      tableEl = nextTable;
      // If track is already visible, also draw destination port arc!
      if (hooks.getActiveShipTrackMmsi() === mmsi && currentShipData.destination_arc) {
        hooks.updateShipDestinationArc(currentShipData);
      }
    }).catch(() => {});
  }

  return box;
}

export function buildAirportPopup(props, coords) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = props.type_pl || 'Lotnisko';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  const codes = [props.icao, props.iata].filter(Boolean).join(' / ');
  title.textContent = codes ? `${props.name} (${codes})` : (props.name || 'Lotnisko');

  const rows = [
    ['Kod ICAO', props.icao],
    ['Kod IATA', props.iata],
    ['Miejscowość', props.municipality],
    ['Kraj', props.country],
    ['Elewacja', Number.isFinite(Number(props.elevation_m)) ? `${props.elevation_m} m n.p.m. (${props.elevation_ft} ft)` : ''],
    ['Pozycja', formatLatLon(coords[1], coords[0], 4)]
  ];
  const safeWiki = sanitizeHttpUrl(props.wikipedia_url);
  if (safeWiki) rows.push(['Wikipedia', { href: safeWiki, text: 'Otwórz artykuł ↗' }]);
  const safeHome = sanitizeHttpUrl(props.home_url);
  if (safeHome) rows.push(['Strona WWW', { href: safeHome, text: 'Strona lotniska ↗' }]);
  rows.push(['Źródło', props.source || 'OurAirports']);

  box.append(cat, title, buildLiveTable(rows));
  return box;
}

export function buildPortPopup(props) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = props.port_size_pl || 'Port morski';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  const portName = String(props.name || 'Port morski').trim();
  title.textContent = portName;

  const depthFmt = (v) => (Number(v) > 0 ? `${Number(v).toFixed(1)} m` : '');
  const safeWiki = sanitizeHttpUrl(props.wikipedia_url);
  const wikiQuery = /^port\b/i.test(portName) ? portName : `Port ${portName}`;
  const wikiUrl = safeWiki || `https://pl.wikipedia.org/w/index.php?search=${encodeURIComponent(wikiQuery)}`;

  box.append(cat, title, buildLiveTable([
    ['Kraj', props.country],
    ['Region', props.state],
    ['Maks. statki', props.max_vessel_size],
    ['Tor wodny (głęb.)', depthFmt(props.channel_depth_m)],
    ['Nabrzeże towarowe', depthFmt(props.cargo_pier_depth_m)],
    ['Terminal paliwowy', depthFmt(props.oil_terminal_depth_m)],
    ['Kotwicowisko', depthFmt(props.anchorage_depth_m)],
    ['Pływy (śr.)', Number(props.tidal_range_m) > 0 ? `${props.tidal_range_m} m` : ''],
    ['Wikipedia', { href: wikiUrl, text: 'Otwórz artykuł ↗' }],
    ['Źródło', props.source || 'NGA World Port Index']
  ]));
  return box;
}

export function buildTransitPopup(props, coords, hooks) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';

  const headerRow = document.createElement('div');
  headerRow.style.display = 'flex';
  headerRow.style.alignItems = 'center';
  headerRow.style.justifyContent = 'space-between';
  headerRow.style.gap = '6px';
  headerRow.style.paddingRight = '18px';

  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = `${props.vehicle_kind || 'Pojazd'} · ${props.operator || 'Komunikacja'}`;

  const srcBadge = document.createElement('span');
  const isGps = props.data_source === 'gps';
  srcBadge.className = `live-src-tag ${isGps ? 'gps' : 'schedule'}`;
  srcBadge.textContent = isGps ? 'GPS na żywo' : 'Wirtualny · wg rozkładu';
  headerRow.append(cat, srcBadge);

  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = `${props.route ? `Linia ${props.route}` : 'Kurs'} → ${props.headsign || 'Kierunek nieznany'}`;

  box.append(headerRow, title);
  if (!isGps) {
    const notice = document.createElement('div');
    notice.className = 'live-virtual-notice';
    if (Number(props.dwell_rem_sec) > 0) {
      notice.textContent = 'Postój na przystanku — pozycja wirtualna wg rozkładu jazdy GTFS.';
    } else if (props.has_shape) {
      notice.textContent = 'Pozycja wirtualna szacowana w czasie rzeczywistym po trasie rozkładu GTFS.';
    } else {
      notice.textContent = 'Pozycja wirtualna szacowana wg rozkładu jazdy GTFS między przystankami.';
    }
    box.appendChild(notice);
  }

  box.append(buildLiveTable([
    ['Przewoźnik', props.carrier || props.operator],
    ['Nr taborowy', props.vehicle_code ? `#${props.vehicle_code}` : ''],
    ['Brygada', props.vehicle_service],
    ['Model pojazdu', props.vehicle_model],
    ['Miasto / Sieć', props.city],
    ['Następny przystanek', props.next_stop ? `${props.next_stop}${props.next_arrival ? ` (${props.next_arrival})` : ''}` : ''],
    ['Poprzedni przystanek', props.prev_stop],
    ['Punktualność', props.delay_label],
    ['Prędkość', Number(props.speed_kmh) > 0 ? `${Math.round(Number(props.speed_kmh))} km/h` : ''],
    ['Kurs', formatHeading(props.heading)],
    ['Pozycja', formatLatLon(coords[1], coords[0], 5)],
    ['Źródło', props.source || 'GTFS / Open Data']
  ]));

  if (hooks.canFollowVehicle?.(props)) {
    const fly = document.createElement('button');
    fly.type = 'button';
    fly.className = 'live-ship-track-btn';
    fly.textContent = hooks.isFollowingVehicle(props) ? 'Zakończ lot' : 'Leć za pojazdem';
    fly.addEventListener('click', () => hooks.followVehicle(props));
    box.append(fly);
  }

  const feedId = String(props.feed_id || '');
  const tripId = String(props.trip_id || '');
  if (feedId && (tripId || props.vehicle_code || props.route)) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'live-ship-track-btn';
    const activeKey = `${feedId}:${tripId || props.vehicle_code || props.route}`;
    const isActive = hooks.getActiveTransitTripKey() === activeKey;
    btn.textContent = isActive ? 'Ukryj trasę kursu' : 'Pokaż trasę i przystanki';
    if (isActive) btn.classList.add('active');

    btn.addEventListener('click', async () => {
      if (hooks.getActiveTransitTripKey() === activeKey) {
        hooks.clearTransitTrip();
        btn.classList.remove('active');
        btn.textContent = 'Pokaż trasę i przystanki';
        return;
      }
      btn.disabled = true;
      btn.textContent = 'Ładowanie trasy kursu...';
      try {
        const ok = await hooks.showTransitTrip(feedId, tripId, {
          vehicleCode: props.vehicle_code,
          line: props.route,
          headsign: props.headsign
        });
        if (ok) {
          btn.classList.add('active');
          btn.textContent = 'Ukryj trasę kursu';
        } else {
          btn.textContent = 'Trasa kursu niedostępna';
        }
      } finally {
        btn.disabled = false;
      }
    });
    box.appendChild(btn);
  }
  return box;
}

export function buildScheduledTripStatusPopup(data, hooks) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';

  const headerRow = document.createElement('div');
  headerRow.style.display = 'flex';
  headerRow.style.alignItems = 'center';
  headerRow.style.justifyContent = 'space-between';
  headerRow.style.gap = '6px';
  headerRow.style.paddingRight = '18px';

  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = `${data.vehicle_kind || 'Pojazd'} · ${data.operator || 'Komunikacja'}`;

  const srcBadge = document.createElement('span');
  srcBadge.className = 'live-src-tag schedule';
  srcBadge.textContent = data.vehicle_status === 'finished' ? 'Kurs zakończony' : 'Kurs planowany';
  headerRow.append(cat, srcBadge);

  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = `${data.route ? `Linia ${data.route}` : 'Kurs'} → ${data.headsign || 'Kierunek'}`;

  const notice = document.createElement('div');
  notice.className = 'live-virtual-notice';
  if (data.vehicle_status === 'not_started') {
    const mins = Number(data.starts_in_min) > 0 ? ` (za ${data.starts_in_min} min)` : '';
    notice.textContent = `Kurs jeszcze nie wyruszył — planowy odjazd z pętli ${data.origin_stop || 'początkowej'} o ${data.departure_time || '--:--'}${mins}.`;
  } else {
    notice.textContent = 'Ten kurs zakończył już przejazd na pętli docelowej.';
  }

  box.append(headerRow, title, notice, buildLiveTable([
    ['Nr taborowy', data.vehicle_code ? `#${data.vehicle_code}` : ''],
    ['Przewoźnik', data.carrier || data.operator],
    ['Przystanek początkowy', data.origin_stop],
    ['Planowy odjazd', data.departure_time]
  ]));

  const clearBtn = document.createElement('button');
  clearBtn.type = 'button';
  clearBtn.className = 'live-ship-track-btn active';
  clearBtn.textContent = 'Ukryj trasę kursu';
  clearBtn.addEventListener('click', () => {
    hooks.clearTransitTrip?.();
  });
  box.appendChild(clearBtn);
  return box;
}

export function buildStopDeparturePopup(props, coords, hooks) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  box.style.minWidth = '265px';

  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = `${props.stop_type || 'Przystanek'} · ${props.city || ''}`;

  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = props.stop_code
    ? `${props.name} (${props.stop_code})`
    : (props.name || 'Przystanek');

  const board = document.createElement('div');
  board.className = 'led-board';

  const head = document.createElement('div');
  head.className = 'led-board-head';
  const headLabel = document.createElement('span');
  headLabel.textContent = 'Tablica odjazdów na żywo';
  const headTime = document.createElement('span');
  headTime.textContent = '...';
  head.append(headLabel, headTime);

  const rowsBox = document.createElement('div');
  rowsBox.className = 'led-board-rows';
  rowsBox.innerHTML = '<div class="led-empty">Ładowanie odjazdów...</div>';

  board.append(head, rowsBox);

  const refreshBtn = document.createElement('button');
  refreshBtn.type = 'button';
  refreshBtn.className = 'live-ship-track-btn';
  refreshBtn.textContent = 'Odśwież tablicę odjazdów';

  const loadBoard = async () => {
    refreshBtn.disabled = true;
    try {
      const qs = new URLSearchParams({
        feed: String(props.feed_id || ''),
        stop_id: String(props.stop_id || ''),
        stop_code: String(props.stop_code || ''),
        name: String(props.name || '')
      });
      const res = await fetch(apiUrl(`/api/live/transit/departures?${qs.toString()}`), {
        credentials: 'same-origin'
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      headTime.textContent = data.updated_at || '';
      rowsBox.innerHTML = '';

      const deps = Array.isArray(data.departures) ? data.departures : [];
      if (deps.length === 0) {
        const empty = document.createElement('div');
        empty.className = 'led-empty';
        empty.textContent = 'Brak najbliższych odjazdów (lub rozkład GTFS jest jeszcze ładowany).';
        rowsBox.appendChild(empty);
        return;
      }

      for (const d of deps) {
        const canLocate = Boolean(d.feed_id && (d.trip_id || d.vehicle_code || d.line));
        const row = document.createElement('button');
        row.type = 'button';
        row.className = canLocate ? 'led-row clickable' : 'led-row';

        const lineText = String(d.line || '?').trim() || '?';
        const lineEl = document.createElement('span');
        const kindLower = String(d.vehicle_kind || '').toLowerCase();
        lineEl.className = `led-line-badge ${kindLower.includes('pociąg') ? 'rail' : kindLower.includes('tramwaj') ? 'tram' : ''}`.trim();
        lineEl.textContent = lineText;
        lineEl.title = lineText;

        const destCol = document.createElement('span');
        destCol.className = 'led-dest-col';
        const dirEl = document.createElement('span');
        dirEl.className = 'led-headsign';
        dirEl.textContent = d.headsign || 'Kierunek';
        dirEl.title = d.headsign || '';
        destCol.appendChild(dirEl);
        if (d.vehicle_code || d.carrier) {
          const fleetEl = document.createElement('span');
          fleetEl.className = 'led-fleet-tag';
          const parts = [];
          if (d.vehicle_code) parts.push(`Tabor #${d.vehicle_code}`);
          if (d.carrier) parts.push(d.carrier);
          if (d.vehicle_service) parts.push(`bryg. ${d.vehicle_service}`);
          fleetEl.textContent = parts.join(' · ');
          destCol.appendChild(fleetEl);
        }

        const timeEl = document.createElement('span');
        timeEl.className = `led-time ${d.is_realtime ? 'rt' : 'sched'}`;
        if (Number(d.in_minutes) <= 60) {
          timeEl.textContent = d.in_minutes <= 0 ? 'TERAZ' : `za ${d.in_minutes} min`;
        } else {
          timeEl.textContent = d.estimated_time || d.scheduled_time || '--:--';
        }
        if (d.is_realtime && Number(d.delay_min) !== 0) {
          const del = document.createElement('span');
          del.className = 'led-delay';
          del.textContent = d.delay_min > 0 ? `+${d.delay_min} min` : `${d.delay_min} min`;
          timeEl.appendChild(del);
        } else if (d.estimated_time) {
          const clk = document.createElement('span');
          clk.className = 'led-delay';
          clk.style.color = '#94a3b8';
          clk.textContent = d.estimated_time;
          timeEl.appendChild(clk);
        }

        row.append(lineEl, destCol, timeEl);
        if (canLocate) {
          const tripKey = `${d.feed_id}:${d.trip_id || d.vehicle_code || d.line}`;
          if (hooks.getActiveTransitTripKey?.() === tripKey) {
            row.classList.add('active');
          }
          row.title = 'Kliknij, aby przenieść mapę do tego pojazdu i zobaczyć jego trasę';
          row.addEventListener('click', async () => {
            row.classList.add('locating');
            try {
              const ok = await hooks.locateTransitTrip?.(d, coords);
              if (ok) {
                rowsBox.querySelectorAll('.led-row.active').forEach((el) => el.classList.remove('active'));
                row.classList.add('active');
              }
            } finally {
              row.classList.remove('locating');
            }
          });
        }
        rowsBox.appendChild(row);
      }
    } catch {
      rowsBox.innerHTML = '<div class="led-empty">Nie udało się pobrać tablicy odjazdów.</div>';
    } finally {
      refreshBtn.disabled = false;
    }
  };

  refreshBtn.addEventListener('click', loadBoard);
  box.append(cat, title, board, refreshBtn, buildLiveTable([
    ['Pozycja', formatLatLon(coords[1], coords[0], 5)]
  ]));

  loadBoard();
  return box;
}

export function buildWeatherPopup(props) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = 'Stacja synoptyczna IMGW-PIB';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = `${props.station || 'Stacja IMGW'} · ${props.temp_label || '--'}`;
  box.append(cat, title);

  if (Number(props.warning_level) > 0 && props.warning_event) {
    const warn = document.createElement('div');
    warn.className = 'live-incident-desc';
    warn.style.borderLeft = '3px solid #f97316';
    warn.style.paddingLeft = '8px';
    warn.style.color = '#fed7aa';
    warn.textContent = `⚠ Ostrzeżenie IMGW st. ${props.warning_level}: ${props.warning_event}${props.warning_text ? ` — ${props.warning_text}` : ''}`;
    box.appendChild(warn);
  }

  box.appendChild(buildLiveTable([
    ['Temperatura', props.temp_label],
    ['Wiatr', Number.isFinite(Number(props.wind_kmh)) ? `${props.wind_kmh} km/h (${formatHeading(props.wind_dir_deg)})` : ''],
    ['Opad (suma)', Number.isFinite(Number(props.precip_mm)) ? `${props.precip_mm} mm` : ''],
    ['Ciśnienie', Number(props.pressure_hpa) > 0 ? `${props.pressure_hpa} hPa` : ''],
    ['Wilgotność', Number(props.humidity_pct) > 0 ? `${props.humidity_pct}%` : ''],
    ['Pomiar', props.measured_at]
  ]));
  return box;
}

const HYDRO_STATUS = {
  alarm: 'Przekroczony stan alarmowy',
  warning: 'Przekroczony stan ostrzegawczy',
  normal: 'Poniżej stanu ostrzegawczego',
  unrated: 'Stacja bez progów alarmowych',
  none: 'Brak aktualnego pomiaru'
};

export function buildHydroPopup(props) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = 'Stan rzeki (IMGW-PIB)';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = [props.river, props.station].filter(Boolean).join(' · ');
  box.append(cat, title);
  if (props.status === 'alarm' || props.status === 'warning') {
    const warn = document.createElement('div');
    warn.className = `live-incident-desc hydro-alert is-${props.status}`;
    warn.textContent = `⚠ ${HYDRO_STATUS[props.status]}`;
    box.appendChild(warn);
  }
  const withUnit = (v, unit) => (Number.isFinite(Number(v)) && v !== null && v !== undefined ? `${Number(v).toLocaleString('pl-PL')} ${unit}` : '');
  const measured = new Date(props.measured_at);
  box.appendChild(buildLiveTable([
    ['Ocena', HYDRO_STATUS[props.status]],
    ['Stan wody', withUnit(props.level_cm, 'cm')],
    ['Stan ostrzegawczy', withUnit(props.warning_cm, 'cm')],
    ['Stan alarmowy', withUnit(props.alarm_cm, 'cm')],
    ['Przepływ', withUnit(props.flow_m3s, 'm³/s')],
    ['Temperatura wody', withUnit(props.water_temp_c, '°C')],
    ['Lód na rzece', props.ice ? 'tak' : ''],
    ['Pomiar', Number.isNaN(measured.getTime()) ? '' : measured.toLocaleString('pl-PL', { dateStyle: 'short', timeStyle: 'short' })]
  ]));
  return box;
}

export function buildAirQualityPopup(props) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = 'Jakość powietrza (GIOŚ)';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = props.name || props.city || 'Stacja GIOŚ';

  const pill = document.createElement('div');
  pill.className = 'gios-aqi-pill';
  pill.style.background = props.index_color || '#64748b';
  pill.textContent = `Indeks: ${props.index_label || 'Brak danych'}`;

  box.append(cat, title, pill, buildLiveTable([
    ['Miasto', props.city],
    ['Adres', props.street],
    ['Pył PM10', props.pm10_label],
    ['Pył PM2.5', props.pm25_label],
    ['Dwutlenek azotu NO₂', props.no2_label],
    ['Ozon O₃', props.o3_label],
    ['Dwutlenek siarki SO₂', props.so2_label],
    ['Pomiar', props.measured_at]
  ]));
  return box;
}

export function buildCameraPopup(props, coords) {
  const box = document.createElement('div');
  box.className = 'poi-click-card live-camera-card';

  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = 'Kamera drogowa na żywo';

  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = props.name || 'Kamera drogowa';

  const imgWrap = document.createElement('div');
  imgWrap.className = 'live-camera-preview';

  const proxyPath = props.snapshot_url || props.image_proxy_url || '';
  const buildImageSrc = () => {
    if (proxyPath) {
      const sep = proxyPath.includes('?') ? '&' : '?';
      return apiUrl(`${proxyPath}${sep}_t=${Date.now()}`);
    }
    return '';
  };

  const imgSrc = buildImageSrc();
  const embedUrl = sanitizeHttpUrl(props.embed_url);
  if (imgSrc) {
    const img = document.createElement('img');
    img.src = imgSrc;
    img.alt = props.name || 'Podgląd kamery';
    img.className = 'live-camera-img';
    img.loading = 'eager';
    img.onerror = () => {
      imgWrap.textContent = 'Klatka chwilowo niedostępna dla tej kamery.';
      imgWrap.classList.add('live-camera-unavailable');
    };
    imgWrap.appendChild(img);

    const refreshBtn = document.createElement('button');
    refreshBtn.type = 'button';
    refreshBtn.className = 'route-action-btn live-camera-refresh';
    refreshBtn.textContent = 'Odśwież obraz';
    refreshBtn.addEventListener('click', () => {
      imgWrap.classList.remove('live-camera-unavailable');
      imgWrap.innerHTML = '';
      img.src = buildImageSrc();
      imgWrap.appendChild(img);
    });
    box.append(cat, title, imgWrap, refreshBtn);
  } else if (embedUrl) {
    const iframe = document.createElement('iframe');
    iframe.src = embedUrl;
    iframe.title = props.name || 'Podgląd kamery na żywo';
    iframe.className = 'live-camera-iframe';
    iframe.loading = 'eager';
    iframe.allow = 'autoplay; fullscreen';
    iframe.allowFullscreen = true;
    iframe.referrerPolicy = 'no-referrer';
    imgWrap.appendChild(iframe);

    const reloadBtn = document.createElement('button');
    reloadBtn.type = 'button';
    reloadBtn.className = 'route-action-btn live-camera-refresh';
    reloadBtn.textContent = 'Przeładuj stream';
    reloadBtn.addEventListener('click', () => {
      iframe.src = embedUrl;
    });
    box.append(cat, title, imgWrap, reloadBtn);
  } else {
    box.append(cat, title);
  }

  const rows = [
    ['Droga / Lokalizacja', props.road || props.subtitle],
    ['Aktualizacja', props.updated_at],
    ['Pozycja', formatLatLon(coords[1], coords[0], 5)],
    ['Źródło', props.source || 'Open Data']
  ];
  const safePage = sanitizeHttpUrl(props.external_url || props.page_url);
  if (safePage) {
    rows.push(['Podgląd zewnętrzny', { href: safePage, text: 'Otwórz kamerę ↗' }]);
  }
  box.appendChild(buildLiveTable(rows));
  return box;
}

export function buildIncidentPopup(props, coords) {
  const box = document.createElement('div');
  box.className = 'poi-click-card';
  const cat = document.createElement('div');
  cat.className = 'poi-click-cat';
  cat.textContent = props.category === 'roadworks' ? 'Roboty drogowe (Live)' : 'Utrudnienie drogowe (Live)';
  const title = document.createElement('div');
  title.className = 'poi-click-title';
  title.textContent = props.title || 'Zdarzenie drogowe';
  box.append(cat, title);

  if (props.description) {
    const desc = document.createElement('div');
    desc.className = 'live-incident-desc';
    desc.textContent = String(props.description);
    box.appendChild(desc);
  }

  box.appendChild(buildLiveTable([
    ['Droga', props.road],
    ['Odcinek', props.subtitle],
    ['Pozycja', formatLatLon(coords[1], coords[0], 5)],
    ['Źródło', props.source || 'Open Data']
  ]));
  return box;
}
