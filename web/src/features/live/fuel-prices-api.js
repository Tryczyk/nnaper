import { apiJson } from '../../core/api.js';

export const FUELS = [
  { key: 'pb95', label: 'Pb95', color: '#3987e5' },
  { key: 'pb98', label: 'Pb98', color: '#d95926' },
  { key: 'diesel', label: 'Diesel (ON)', color: '#199e70' }
];

export const formatPrice = (v) => Number(v).toFixed(2).replace('.', ',');

export function formatDay(iso) {
  const [y, m, d] = String(iso || '').split('-');
  return d ? `${d}.${m}.${y}` : '';
}

export const fetchFuelPrices = () => apiJson('/api/live/fuel-prices?history=1', { skipAuthEvent: true });

/** Obowiązująca cena maksymalna wybranego paliwa (zł/l) albo null. */
export async function fetchCurrentFuelPrice(fuelKey) {
  const { current } = await apiJson('/api/live/fuel-prices', { skipAuthEvent: true });
  const price = Number(current?.[fuelKey]);
  return price > 0 ? price : null;
}
