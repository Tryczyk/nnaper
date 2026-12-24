import { apiJson } from '../../core/api.js';

const FREEZING = [56, 57, 66, 67];
const isStorm = (code) => code >= 95;
const isSnow = (code) => (code >= 71 && code <= 77) || code === 85 || code === 86;

export function describeWeather(code, precipMm) {
  if (code === null || code === undefined) return precipMm > 0 ? 'opad' : 'brak opisu';
  if (isStorm(code)) return 'burza';
  if (FREEZING.includes(code)) return 'marznący deszcz';
  if (isSnow(code)) return 'śnieg';
  if (code >= 80) return 'przelotny deszcz';
  if (code >= 61) return 'deszcz';
  if (code >= 51) return 'mżawka';
  if (code >= 45) return 'mgła';
  if (code === 3) return 'pochmurno';
  return code === 0 ? 'bezchmurnie' : 'częściowe zachmurzenie';
}

/** Powód ostrzeżenia dla kierowcy albo pusty tekst. */
export function weatherHazard(p) {
  const code = p.weather_code;
  if (isStorm(code)) return 'burza';
  if (FREEZING.includes(code)) return 'marznący deszcz';
  if (p.precip_mm >= 0.2 && (isSnow(code) || p.temp_c <= 0.5)) return 'śliska droga';
  if (p.precip_mm >= 4) return 'ulewa';
  if (p.gust_kmh >= 65) return 'silne porywy wiatru';
  if (code === 45 || code === 48) return 'mgła';
  return '';
}

const known = (v) => v !== null && v !== undefined;
const time = (iso) => new Date(iso).toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });

export function weatherRowText(p) {
  const parts = [`${time(p.eta)}, ${Math.round(p.km)} km`, describeWeather(p.weather_code, p.precip_mm)];
  if (known(p.temp_c)) parts.push(`${Math.round(p.temp_c)}°C`);
  if (p.precip_mm > 0) parts.push(`opad ${p.precip_mm.toLocaleString('pl-PL')} mm/h`);
  if (known(p.precip_probability)) parts.push(`szansa opadu ${Math.round(p.precip_probability)}%`);
  if (known(p.wind_kmh)) parts.push(`wiatr ${Math.round(p.wind_kmh)}${known(p.gust_kmh) ? `, porywy ${Math.round(p.gust_kmh)}` : ''} km/h`);
  return parts.join(' · ');
}

const localInputValue = (date) => new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);

/** Prognoza na godzinę dojazdu do kolejnych miejsc trasy. Pobierana dopiero po kliknięciu. */
export function mountRouteWeather(box, coordinates, durationS) {
  if (!box) return;
  const row = document.createElement('div');
  row.className = 'route-weather-controls';
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'route-clean-btn route-clean-btn-blue';
  button.textContent = 'Pogoda na trasie';
  const label = document.createElement('label');
  label.textContent = 'Wyjazd ';
  const input = document.createElement('input');
  input.type = 'datetime-local';
  const now = new Date();
  input.min = localInputValue(now);
  input.max = localInputValue(new Date(now.getTime() + 5 * 86_400_000));
  input.value = input.min;
  label.appendChild(input);
  row.append(button, label);
  const out = document.createElement('div');
  out.className = 'route-briefing-weather';
  out.setAttribute('aria-live', 'polite');
  box.replaceChildren(row, out);

  const note = (text, className = 'route-briefing-loading') => {
    const el = document.createElement('div');
    el.className = className;
    el.textContent = text;
    return el;
  };
  let runId = 0;
  async function load() {
    const run = ++runId;
    const depart = new Date(input.value);
    out.replaceChildren(note('Pobieranie prognozy…'));
    try {
      const data = await apiJson('/api/route/weather', {
        method: 'POST',
        json: { coordinates, duration_s: durationS, depart_at: Number.isNaN(depart.getTime()) ? null : depart.toISOString() },
        skipAuthEvent: true
      });
      if (run !== runId) return;
      const hazards = new Map();
      for (const p of data.points) {
        const reason = weatherHazard(p);
        if (reason && !hazards.has(reason)) hazards.set(reason, p);
      }
      out.replaceChildren(
        ...[...hazards].map(([reason, p]) => note(`⚠ ${reason}: ok. ${time(p.eta)}, ${Math.round(p.km)} km od startu`, 'route-briefing-warning')),
        ...data.points.map((p) => note(weatherRowText(p), 'route-briefing-weather-row')),
        note(`Prognoza: ${data.source}`)
      );
    } catch (err) {
      if (run === runId) out.replaceChildren(note(err?.message || 'Nie udało się pobrać prognozy.'));
    }
  }
  button.addEventListener('click', load);
  input.addEventListener('change', () => { if (runId) load(); });
}
