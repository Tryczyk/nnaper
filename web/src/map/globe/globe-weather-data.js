import { apiFetch, apiJson } from '../../core/api.js';
import { refreshing } from '../refreshing.js';

export function createGlobeWeatherData({ onClouds, onAurora }) {
  return {
    needClouds: refreshing(30 * 60_000, async () => {
      const res = await apiFetch('/api/live/clouds', { skipAuthEvent: true });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      onClouds(await createImageBitmap(await res.blob()));
    }, 'chmury'),

    needAurora: refreshing(10 * 60_000, async () => {
      const data = await apiJson('/api/live/aurora', { skipAuthEvent: true });
      onAurora({ ...data, grid: Uint8Array.from(atob(data.grid), (c) => c.charCodeAt(0)) });
    }, 'zorza')
  };
}

/** Opis dla ludzi: czy najbliższej doby zorza może być widoczna w Polsce. */
export function auroraText(data) {
  if (!data) return 'Zorza: wczytuję prognozę';
  const where = {
    country: 'możliwa w całej Polsce, jeśli nie będzie chmur',
    north: 'możliwa nisko nad horyzontem na północy Polski',
    none: 'w Polsce raczej niewidoczna'
  }[data.in_poland];
  if (!where) return 'Zorza: brak prognozy dla Polski';
  return `Zorza do jutra: ${where} (Kp do ${Number(data.max_kp_24h).toLocaleString('pl-PL', { maximumFractionDigits: 1 })})`;
}
