import { describeWeather } from '../features/routing/route-weather.js';
import { auroraText } from './globe/globe-weather-data.js';
import { mapTime } from './map-time.js';
import { sunTimes } from './sun.js';

const time = (date) => date.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
const midnight = () => new Date(new Date().setHours(0, 0, 0, 0));
const minutesOf = (date) => date.getHours() * 60 + date.getMinutes();

export function weatherText(w) {
  if (!w) return 'Pogoda: brak danych dla tego miejsca';
  const parts = [describeWeather(w.code, w.precip)];
  if (w.temp !== null) parts.push(`${Math.round(w.temp)}°C`);
  if (w.windKmh !== null) parts.push(`wiatr ${Math.round(w.windKmh)} km/h`);
  const text = parts.join(', ');
  return text[0].toUpperCase() + text.slice(1);
}

export function sunText({ sunrise, sunset }) {
  return sunrise && sunset ? `Wschód ${time(sunrise)}, zachód ${time(sunset)}` : 'Dziś bez wschodu lub zachodu słońca';
}

const HTML = `
  <div data-part="city">
    <div class="sky-row"><label for="sky-time">Godzina</label><output id="sky-clock" for="sky-time"></output><button type="button" class="sky-link" id="sky-now">Teraz</button></div>
    <input type="range" id="sky-time" min="0" max="1435" step="5">
    <p id="sky-sun"></p>
    <label class="sky-check"><input type="checkbox" id="sky-weather"> Prawdziwa pogoda</label>
    <p id="sky-weather-text"></p>
  </div>
  <div data-part="globe">
    <label class="sky-check"><input type="checkbox" data-show="clouds"> Chmury z satelitów</label>
    <label class="sky-check"><input type="checkbox" data-show="aurora"> Zorza polarna</label>
    <p id="sky-aurora"></p>
    <label class="sky-check"><input type="checkbox" id="sky-wind"> Wiatr</label>
    <p id="sky-wind-text"></p>
    <label class="sky-check"><input type="checkbox" data-show="quakes"> Trzęsienia ziemi</label>
    <p id="sky-quakes"><span></span> <button type="button" class="sky-link">Pokaż</button></p>
    <div class="sky-row">
      <button type="button" class="sky-btn" id="sky-iss"></button>
      <button type="button" class="sky-btn" id="sky-fast">30× szybciej</button>
    </div>
    <p id="sky-status" role="status"></p>
  </div>`;

/** Zawartość okienka „Słońce i pogoda” (miasto 3D) albo „Niebo” (glob). */
export function createSkyPanel(basemap) {
  const root = document.createElement('div');
  root.className = 'sky-panel';
  root.id = 'sky-panel';
  root.hidden = true;
  root.innerHTML = HTML;
  const $ = (selector) => root.querySelector(selector);
  const slider = $('#sky-time');
  let pending = 0;
  let clock = null;

  slider.addEventListener('input', () => {
    if (pending) return;
    pending = requestAnimationFrame(() => {
      pending = 0;
      const date = midnight();
      date.setMinutes(Number(slider.value));
      basemap.setTime(date);
    });
  });
  $('#sky-now').addEventListener('click', () => basemap.setTime(null));
  $('#sky-weather').addEventListener('change', (e) => basemap.sky.setWeatherOn(e.target.checked));
  root.querySelectorAll('[data-show]').forEach((box) => box.addEventListener('change', () => basemap.globe.setShown(box.dataset.show, box.checked)));
  $('#sky-wind').addEventListener('change', (e) => basemap.wind.setOn(e.target.checked));
  $('#sky-quakes button').addEventListener('click', () => basemap.globe.quakes.showStrongest());
  $('#sky-iss').addEventListener('click', async () => {
    const on = !basemap.globe.isFollowing();
    const ok = await basemap.globe.setFollowing(on);
    $('#sky-status').textContent = ok ? '' : 'Brak danych orbity ISS, spróbuj za chwilę.';
  });
  $('#sky-fast').addEventListener('click', () => {
    basemap.globe.setFast(mapTime.rate() === 1);
    sync();
  });

  function sync() {
    if (root.hidden) return;
    const part = basemap.skyPart();
    root.querySelectorAll('[data-part]').forEach((el) => { el.hidden = el.dataset.part !== part; });
    if (part === 'city') {
      const now = mapTime.now();
      if (!pending && document.activeElement !== slider) slider.value = minutesOf(now);
      const text = time(now);
      $('#sky-clock').textContent = text;
      slider.setAttribute('aria-valuetext', text);
      $('#sky-now').hidden = mapTime.isLive();
      const center = basemap.getCenter();
      $('#sky-sun').textContent = sunText(sunTimes(midnight(), center.lng, center.lat));
      const on = basemap.sky.isWeatherOn();
      $('#sky-weather').checked = on;
      $('#sky-weather-text').hidden = !on;
      $('#sky-weather-text').textContent = weatherText(basemap.sky.current());
    } else if (part === 'globe') {
      root.querySelectorAll('[data-show]').forEach((box) => { box.checked = basemap.globe.isShown(box.dataset.show); });
      $('#sky-aurora').textContent = auroraText(basemap.globe.aurora());
      $('#sky-wind').checked = basemap.wind.isOn();
      $('#sky-wind-text').textContent = basemap.wind.isOn() ? `W środku mapy: ${basemap.wind.text()}` : '';
      const quakes = basemap.globe.isShown('quakes') ? basemap.globe.quakes.summary() : '';
      $('#sky-quakes').hidden = !quakes;
      $('#sky-quakes span').textContent = quakes;
      const following = basemap.globe.isFollowing();
      $('#sky-iss').textContent = following ? 'Zakończ lot' : 'Leć za ISS';
      $('#sky-iss').setAttribute('aria-pressed', String(following));
      $('#sky-fast').hidden = !following;
      $('#sky-fast').setAttribute('aria-pressed', String(mapTime.rate() > 1));
    }
  }

  mapTime.onChange(sync);
  return {
    root,
    sync,
    setOpen(open) {
      root.hidden = !open;
      clearInterval(clock);
      if (open) clock = setInterval(sync, 20_000);
      sync();
    },
    destroy: () => clearInterval(clock)
  };
}
