/** Data YYYY-MM-DD w strefie czasowej przeglądarki (toISOString() zwraca dzień UTC). */
export function localDateString(value = new Date()) {
  const d = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}
