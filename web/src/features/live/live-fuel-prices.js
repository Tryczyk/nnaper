import { apiJson } from '../../core/api.js';
import { escapeHtml, sanitizeHttpUrl } from '../../core/dom.js';

const FUELS = [
  { key: 'pb95', label: 'Pb95' },
  { key: 'pb98', label: 'Pb98' },
  { key: 'diesel', label: 'Diesel (ON)' }
];

const REFRESH_MS = 30 * 60 * 1000;

const formatPrice = (v) => Number(v).toFixed(2).replace('.', ',');

function formatDay(iso) {
  const [y, m, d] = String(iso || '').split('-');
  return d ? `${d}.${m}.${y}` : '';
}

function changeHtml(current, previous) {
  if (!Number.isFinite(previous)) return '';
  const diff = Math.round((current - previous) * 100);
  if (diff === 0) return '<span class="fuel-change">bez zmian</span>';
  const cls = diff > 0 ? 'is-up' : 'is-down';
  return `<span class="fuel-change ${cls}">${diff > 0 ? '+' : '−'}${Math.abs(diff)} gr</span>`;
}

function link(url, text) {
  const safe = sanitizeHttpUrl(url);
  const label = escapeHtml(text);
  return safe ? `<a href="${escapeHtml(safe)}" target="_blank" rel="noopener noreferrer">${label}</a>` : label;
}

export function formatFuelPricesHtml(data) {
  const { current, previous, upcoming } = data || {};
  const source = `Źródło: ${link(data?.source_url, data?.source || '')}`;
  if (!current) {
    return `<div class="fuel-note">Brak obowiązującej ceny maksymalnej paliw.</div><div class="fuel-note">${source}</div>`;
  }
  const tiles = FUELS.map(({ key, label }) => `
    <div class="fuel-tile">
      <span class="fuel-name">${label}</span>
      <strong class="fuel-price">${formatPrice(current[key])} zł</strong>
      ${changeHtml(current[key], previous?.[key])}
    </div>`).join('');
  const next = upcoming
    ? `<div class="fuel-note fuel-upcoming">Od ${formatDay(upcoming.valid_from)}: ${FUELS.map(({ key, label }) => `${label} <strong>${formatPrice(upcoming[key])}</strong>`).join(' · ')}</div>`
    : '';
  const act = current.monitor_polski ? ` (${link(current.url, current.monitor_polski)})` : '';
  return `
    <div class="fuel-tiles">${tiles}</div>
    ${next}
    <div class="fuel-note">Najwyższe dozwolone ceny za litr w całej Polsce od ${formatDay(current.valid_from)}${act}. Stacja może sprzedawać taniej. LPG nie jest objęte limitem.</div>
    <div class="fuel-note">${source}</div>`;
}

export function createFuelPricesController(el) {
  let loadedAt = 0;
  let loading = false;

  async function load() {
    if (!el || loading || Date.now() - loadedAt < REFRESH_MS) return;
    loading = true;
    try {
      el.innerHTML = formatFuelPricesHtml(await apiJson('/api/live/fuel-prices', { skipAuthEvent: true }));
      loadedAt = Date.now();
    } catch {
      if (!loadedAt) el.innerHTML = '<div class="fuel-note">Nie udało się pobrać cen paliw. Otwórz panel ponownie za chwilę.</div>';
    } finally {
      loading = false;
    }
  }

  return { load };
}
