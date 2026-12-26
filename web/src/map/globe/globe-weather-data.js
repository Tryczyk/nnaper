import { apiFetch, apiJson } from '../../core/api.js';

const RETRY_MS = 60_000;

/** Dane pobierane dopiero, gdy są potrzebne, i odświeżane co `ttl`; po błędzie następna próba za minutę. */
function refreshing(ttl, load, label) {
  let next = 0;
  let loading = false;
  return () => {
    if (loading || Date.now() < next) return;
    loading = true;
    load()
      .then(() => { next = Date.now() + ttl; })
      .catch((err) => {
        next = Date.now() + RETRY_MS;
        console.warn(`Glob: brak danych (${label})`, err?.message || err);
      })
      .finally(() => { loading = false; });
  };
}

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
