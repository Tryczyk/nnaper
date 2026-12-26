import { apiJson } from '../../core/api.js';
import { escapeHtml } from '../../core/dom.js';
import { readJSON, writeJSON } from '../../core/storage.js';
import { fetchCurrentFuelPrice, FUELS } from '../live/fuel-prices-api.js';
import { computeTripFuelEstimate } from '../live/live-helpers.js';
import { mountRouteWeather } from './route-weather.js';

const DEFAULT_FUEL = { burn: 7.0, price: 6.4 };
const OWN_PRICE = 'own';

export function createRouteBriefingRenderer({ map, routePlannerStats, getCalcId, onCamerasLoaded }) {
  async function fetchAndRenderRouteBriefing(routeCoords, calculationId) {
    const box = routePlannerStats?.querySelector('#route-briefing-box');
    if (!box) return;
    box.style.display = 'flex';
    box.innerHTML = '<div class="route-briefing-loading">Analiza fotoradarów, OPP i pogody IMGW na trasie...</div>';

    try {
      const data = await apiJson('/api/route/briefing', {
        method: 'POST',
        json: { coordinates: routeCoords },
        skipAuthEvent: true
      });
      if (calculationId && calculationId !== getCalcId()) return;
      const targetBox = routePlannerStats?.querySelector('#route-briefing-box');
      if (!targetBox) return;

      targetBox.replaceChildren();
      const title = document.createElement('div');
      title.className = 'route-briefing-title';
      title.textContent = 'Raport trasy (CANARD + IMGW)';
      targetBox.appendChild(title);

      const badges = document.createElement('div');
      badges.className = 'route-briefing-badges';
      const addBadge = (text, cls) => {
        const span = document.createElement('span');
        span.className = `route-briefing-badge ${cls}`;
        span.textContent = text;
        badges.appendChild(span);
      };
      addBadge(`Fotoradary punktowe: ${data.speed_cameras_count || 0}`, data.speed_cameras_count > 0 ? 'warn' : 'ok');
      addBadge(`Odcinkowe (OPP): ${data.opp_count || 0}`, data.opp_count > 0 ? 'opp' : 'ok');
      addBadge(`RedLight: ${data.red_light_count || 0}`, data.red_light_count > 0 ? 'danger' : 'ok');
      targetBox.appendChild(badges);

      if (Array.isArray(data.warnings) && data.warnings.length > 0) {
        data.warnings.forEach((w) => {
          const warnEl = document.createElement('div');
          warnEl.className = 'route-briefing-warning';
          warnEl.textContent = `⚠ IMGW st. ${w.level}: ${w.event} (${w.station})${w.text ? ` — ${w.text}` : ''}`;
          targetBox.appendChild(warnEl);
        });
      }

      if (Array.isArray(data.weather_points) && data.weather_points.length > 0) {
        const weatherList = document.createElement('div');
        weatherList.className = 'route-briefing-weather';
        data.weather_points.forEach((wp) => {
          const row = document.createElement('div');
          row.className = 'route-briefing-weather-row';
          const tempStr = wp.has_temp ? `${Number(wp.temp_c).toFixed(1)}°C` : '--';
          const rainStr = Number(wp.precip_mm) > 0 ? ` · opad ${wp.precip_mm} mm` : '';
          row.textContent = `${wp.label} (${wp.station}): ${tempStr} · wiatr ${Math.round(wp.wind_kmh || 0)} km/h${rainStr}`;
          weatherList.appendChild(row);
        });
        targetBox.appendChild(weatherList);
      }

      const cams = (Array.isArray(data.cameras) ? data.cameras : []).filter((c) => c.on_route !== false);
      if (!calculationId || calculationId === getCalcId()) {
        onCamerasLoaded?.(cams, routeCoords);
      }

      const makeCameraButton = (cam) => {
        const btn = document.createElement('button');
        btn.type = 'button';
        const isSectional = cam.measurement_type === 'sectional' || cam.category === 'average_speed';
        btn.className = isSectional
          ? 'route-briefing-cam-item route-briefing-cam-sectional'
          : 'route-briefing-cam-item route-briefing-cam-point';
        const typeLabel = cam.label || (isSectional ? 'Odcinkowy (OPP)' : 'Fotoradar punktowy');
        const parts = [`${Number(cam.km_from_start || 0).toFixed(1)} km`, typeLabel];
        if (isSectional && Number(cam.section_length_m) >= 50) {
          parts.push(`odcinek ${(Number(cam.section_length_m) / 1000).toFixed(1)} km`);
        }
        if (cam.road_ref) parts.push(cam.road_ref);
        if (cam.maxspeed) parts.push(`${cam.maxspeed} km/h`);
        if (cam.locality) parts.push(cam.locality);
        btn.textContent = parts.join(' · ');
        btn.title = `${cam.name || typeLabel} (${cam.source}) — kliknij, aby przybliżyć`;
        btn.addEventListener('click', () => {
          if (Number.isFinite(Number(cam.lon)) && Number.isFinite(Number(cam.lat))) {
            map.flyTo({ center: [Number(cam.lon), Number(cam.lat)], zoom: 16, duration: 750 });
          }
        });
        return btn;
      };

      if (cams.length > 0) {
        const camList = document.createElement('div');
        camList.className = 'route-briefing-cam-list';
        cams.forEach((cam) => camList.appendChild(makeCameraButton(cam)));
        targetBox.appendChild(camList);
      }
    } catch {
      const targetBox = routePlannerStats?.querySelector('#route-briefing-box');
      if (targetBox) targetBox.style.display = 'none';
    }
  }

  function renderRouteStatsWithFuel(distanceMeters, durationSeconds, extraStats = '', routeCoords = [], calculationId = 0) {
    if (!routePlannerStats) return;
    const distKm = Math.max(0, Number(distanceMeters) || 0) / 1000;
    const durMin = Math.round((Number(durationSeconds) || 0) / 60);
    const savedFuel = { ...DEFAULT_FUEL, ...readJSON('nnaper_fuel_calc', null) };
    const burn = Number.isFinite(Number(savedFuel.burn)) ? Number(savedFuel.burn) : DEFAULT_FUEL.burn;
    const price = Number.isFinite(Number(savedFuel.price)) ? Number(savedFuel.price) : DEFAULT_FUEL.price;
    // Zapis sprzed wyboru paliwa: cena inna niż domyślna była wpisana ręcznie.
    const fuel = savedFuel.fuel || (price === DEFAULT_FUEL.price ? 'pb95' : OWN_PRICE);

    const est = computeTripFuelEstimate(distKm, burn, price);
    routePlannerStats.innerHTML = `
      <div><strong>Dystans: ${distKm.toFixed(1)} km | Czas: ${durMin} min</strong></div>
      ${extraStats ? `<div class="route-stats-extra">${escapeHtml(extraStats)}</div>` : ''}
      <div class="route-fuel-calc">
        <div class="route-fuel-inputs">
          <label>Spalanie <input type="number" id="route-fuel-burn" min="0" max="40" step="0.1" value="${burn}" /> L/100</label>
          <label>Paliwo <select id="route-fuel-type">
            ${FUELS.map((f) => `<option value="${f.key}">${f.label}</option>`).join('')}
            <option value="${OWN_PRICE}">własna cena</option>
          </select></label>
          <label>Cena <input type="number" id="route-fuel-price" min="0" max="25" step="0.05" value="${price}" /> zł/L</label>
        </div>
        <div class="route-fuel-result" id="route-fuel-result">Szac. paliwo: <strong>${est.liters.toFixed(1)} L</strong> (~<strong>${est.cost.toFixed(0)} zł</strong>)</div>
      </div>
      <div id="route-weather-box" class="route-weather-box"></div>
      <div id="route-briefing-box" class="route-briefing-box" style="display: none;"></div>
    `;

    const burnInput = routePlannerStats.querySelector('#route-fuel-burn');
    const priceInput = routePlannerStats.querySelector('#route-fuel-price');
    const resEl = routePlannerStats.querySelector('#route-fuel-result');
    const fuelSelect = routePlannerStats.querySelector('#route-fuel-type');
    fuelSelect.value = fuel;
    if (!fuelSelect.value) fuelSelect.value = OWN_PRICE;
    const recalc = () => {
      const b = parseFloat(burnInput?.value) || 0;
      const p = parseFloat(priceInput?.value) || 0;
      writeJSON('nnaper_fuel_calc', { burn: b, price: p, fuel: fuelSelect.value });
      const next = computeTripFuelEstimate(distKm, b, p);
      if (resEl) {
        resEl.innerHTML = `Szac. paliwo: <strong>${next.liters.toFixed(1)} L</strong> (~<strong>${next.cost.toFixed(0)} zł</strong>)`;
      }
    };
    burnInput?.addEventListener('input', recalc);
    priceInput?.addEventListener('input', () => {
      fuelSelect.value = OWN_PRICE;
      recalc();
    });
    const applyCpnPrice = async () => {
      const wanted = fuelSelect.value;
      if (wanted === OWN_PRICE) return;
      const cpn = await fetchCurrentFuelPrice(wanted).catch(() => null);
      if (cpn === null || fuelSelect.value !== wanted) return; // zostaje ostatnia znana cena
      priceInput.value = cpn;
      recalc();
    };
    fuelSelect.addEventListener('change', () => {
      recalc();
      applyCpnPrice();
    });
    applyCpnPrice();

    if (Array.isArray(routeCoords) && routeCoords.length >= 2) {
      mountRouteWeather(routePlannerStats.querySelector('#route-weather-box'), routeCoords, Number(durationSeconds) || 0);
      fetchAndRenderRouteBriefing(routeCoords, calculationId);
    }
  }

  return { renderRouteStatsWithFuel };
}
