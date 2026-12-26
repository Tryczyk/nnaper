import { apiJson } from '../../core/api.js';
import { refreshing } from '../refreshing.js';
import { createWindField, windText } from './wind-field.js';
import { createWindParticles, WIND_COLORS } from './wind-particles.js';

const CHECK_MS = 60_000;

/** Wiatr na żywo na zwykłej mapie i na globie. */
export function createWind(map, { overlay, lowPower }) {
  const listeners = new Set();
  const particles = createWindParticles(map, { lowPower });
  let on = false;
  let field = null;
  let timer = null;
  let failed = false;

  const notify = () => listeners.forEach((fn) => fn());
  const need = refreshing(30 * 60_000, async () => {
    try {
      field = createWindField(await apiJson('/api/live/wind', { skipAuthEvent: true }));
      failed = false;
    } catch (err) {
      failed = !field;
      throw err;
    } finally {
      particles.setField(field);
      overlay.toggle(particles, on && Boolean(field));
      notify();
    }
  }, 'wiatr');

  return {
    isOn: () => on,
    setOn(next) {
      if (next === on) return;
      on = next;
      clearInterval(timer);
      if (on) {
        need();
        timer = setInterval(() => { if (!document.hidden) need(); }, CHECK_MS);
        map.on('moveend', notify);
      } else map.off('moveend', notify);
      overlay.toggle(particles, on && Boolean(field));
      notify();
    },
    setMode(mode) {
      const colors = WIND_COLORS[mode === 'light' ? 'light' : 'dark'];
      particles.setColors(colors);
      // Legenda w Centrum Live ma te same kolory co smugi.
      colors.forEach((color, i) => document.documentElement.style.setProperty(`--wind-${i}`, color));
    },
    /** Wiatr w środku mapy słowami; pusty, gdy wyłączony. */
    text() {
      if (!on) return '';
      if (!field) return failed ? 'brak danych, spróbuję za minutę' : 'wczytuję';
      const { lng, lat } = map.getCenter();
      return windText(field.at(lng, lat, [0, 0]));
    },
    onChange(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    }
  };
}
