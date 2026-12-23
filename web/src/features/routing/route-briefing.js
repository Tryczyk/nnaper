import { apiJson } from '../../core/api.js';
import { escapeHtml } from '../../core/dom.js';
import { readJSON, writeJSON } from '../../core/storage.js';
import { computeTripFuelEstimate } from '../live/live-helpers.js';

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
      addBadge(`Fotoradary: ${data.speed_cameras_count || 0}`, data.speed_cameras_count > 0 ? 'warn' : 'ok');
      addBadge(`OPP: ${data.opp_count || 0}`, data.opp_count > 0 ? 'opp' : 'ok');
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
      const nearbyCams = Array.isArray(data.nearby_cameras)
        ? data.nearby_cameras
        : (Array.isArray(data.cameras) ? data.cameras.filter((c) => c.on_route === false) : []);
      if (!calculationId || calculationId === getCalcId()) {
        onCamerasLoaded?.(cams);
      }

      const makeCameraButton = (cam, isNearby = false) => {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = isNearby ? 'route-briefing-cam-item route-briefing-cam-nearby' : 'route-briefing-cam-item';
        const parts = [`${Number(cam.km_from_start || 0).toFixed(1)} km`, cam.label];
        if (cam.road_ref) parts.push(cam.road_ref);
        if (cam.maxspeed) parts.push(`${cam.maxspeed} km/h`);
        if (cam.locality) parts.push(cam.locality);
        if (isNearby && Number(cam.distance_m) > 0) parts.push(`~${Math.round(Number(cam.distance_m))} m obok`);
        btn.textContent = parts.join(' · ');
        btn.title = `${cam.name || cam.label} (${cam.source})${isNearby ? ' — kamera w pobliżu / droga boczna' : ''} — kliknij, aby przybliżyć`;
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
        cams.forEach((cam) => camList.appendChild(makeCameraButton(cam, false)));
        targetBox.appendChild(camList);
      }

      if (nearbyCams.length > 0) {
        const nearDetails = document.createElement('details');
        nearDetails.className = 'route-briefing-nearby-details';
        const nearSummary = document.createElement('summary');
        nearSummary.className = 'route-briefing-nearby-summary';
        nearSummary.textContent = `W pobliżu trasy (${nearbyCams.length} poza osią przejazdu)`;
        nearDetails.appendChild(nearSummary);
        const nearList = document.createElement('div');
        nearList.className = 'route-briefing-cam-list';
        nearbyCams.forEach((cam) => nearList.appendChild(makeCameraButton(cam, true)));
        nearDetails.appendChild(nearList);
        targetBox.appendChild(nearDetails);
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
    const savedFuel = readJSON('nnaper_fuel_calc', null) || { burn: 7.0, price: 6.4 };
    const burn = Number.isFinite(Number(savedFuel.burn)) ? Number(savedFuel.burn) : 7.0;
    const price = Number.isFinite(Number(savedFuel.price)) ? Number(savedFuel.price) : 6.4;

    const est = computeTripFuelEstimate(distKm, burn, price);
    routePlannerStats.innerHTML = `
      <div><strong>Dystans: ${distKm.toFixed(1)} km | Czas: ${durMin} min</strong></div>
      ${extraStats ? `<div class="route-stats-extra">${escapeHtml(extraStats)}</div>` : ''}
      <div class="route-fuel-calc">
        <div class="route-fuel-inputs">
          <label>Spalanie <input type="number" id="route-fuel-burn" min="0" max="40" step="0.1" value="${burn}" /> L/100</label>
          <label>Cena <input type="number" id="route-fuel-price" min="0" max="25" step="0.05" value="${price}" /> zł/L</label>
        </div>
        <div class="route-fuel-result" id="route-fuel-result">Szac. paliwo: <strong>${est.liters.toFixed(1)} L</strong> (~<strong>${est.cost.toFixed(0)} zł</strong>)</div>
      </div>
      <div id="route-briefing-box" class="route-briefing-box" style="display: none;"></div>
    `;

    const burnInput = routePlannerStats.querySelector('#route-fuel-burn');
    const priceInput = routePlannerStats.querySelector('#route-fuel-price');
    const resEl = routePlannerStats.querySelector('#route-fuel-result');
    const recalc = () => {
      const b = parseFloat(burnInput?.value) || 0;
      const p = parseFloat(priceInput?.value) || 0;
      writeJSON('nnaper_fuel_calc', { burn: b, price: p });
      const next = computeTripFuelEstimate(distKm, b, p);
      if (resEl) {
        resEl.innerHTML = `Szac. paliwo: <strong>${next.liters.toFixed(1)} L</strong> (~<strong>${next.cost.toFixed(0)} zł</strong>)`;
      }
    };
    burnInput?.addEventListener('input', recalc);
    priceInput?.addEventListener('input', recalc);

    if (Array.isArray(routeCoords) && routeCoords.length >= 2) {
      fetchAndRenderRouteBriefing(routeCoords, calculationId);
    }
  }

  return { renderRouteStatsWithFuel };
}
