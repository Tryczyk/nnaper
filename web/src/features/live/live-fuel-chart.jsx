import { useState } from 'react';
import { localDateString } from '../../core/local-date.js';
import { FUELS, formatDay, formatPrice } from './fuel-prices-api.js';

const W = 340;
const H = 160;
const BOX = { left: 30, right: 8, top: 8, bottom: 20 };
const DAY_MS = 86400000;
const RANGES = [{ days: 30, label: '30 dni' }, { days: 90, label: '90 dni' }, { days: 0, label: 'Całość' }];

const dayNumber = (iso) => Math.round(Date.parse(`${iso}T00:00:00Z`) / DAY_MS);
const isoDay = (n) => new Date(n * DAY_MS).toISOString().slice(0, 10);

/**
 * Punkty od ostatnich `days` dni (0 = całość). Cena obowiązuje do następnej zmiany,
 * więc ostatnia zmiana sprzed zakresu wchodzi na jego początek.
 */
export function sliceFuelHistory(history, days, today) {
  const points = (history || []).map((p) => ({ ...p, day: dayNumber(p.valid_from) })).filter((p) => Number.isFinite(p.day));
  if (!points.length) return { points: [], from: 0, to: 0 };
  const to = Math.max(dayNumber(today), points[points.length - 1].day);
  const from = days ? Math.max(points[0].day, to - days) : points[0].day;
  const before = points.filter((p) => p.day <= from).pop();
  const inside = points.filter((p) => p.day > from);
  return { points: before ? [{ ...before, day: from }, ...inside] : inside, from, to };
}

export function FuelChart({ history, today = localDateString() }) {
  const [days, setDays] = useState(90);
  const [hoverDay, setHoverDay] = useState(null);
  const { points, from, to } = sliceFuelHistory(history, days, today);
  if (points.length < 2) return null;

  const values = points.flatMap((p) => FUELS.map((f) => p[f.key]));
  const lo = Math.floor(Math.min(...values) * 2) / 2;
  const hi = Math.max(lo + 0.5, Math.ceil(Math.max(...values) * 2) / 2);
  const tickStep = hi - lo > 2.5 ? 1 : 0.5;
  const ticks = [];
  for (let v = Math.ceil(lo / tickStep) * tickStep; v <= hi; v += tickStep) ticks.push(v);

  const x = (day) => BOX.left + ((day - from) / Math.max(1, to - from)) * (W - BOX.left - BOX.right);
  const y = (v) => BOX.top + ((hi - v) / (hi - lo)) * (H - BOX.top - BOX.bottom);
  const path = (key) => points
    .map((p, i) => (i ? `H${x(p.day).toFixed(1)}V${y(p[key]).toFixed(1)}` : `M${x(p.day).toFixed(1)} ${y(p[key]).toFixed(1)}`))
    .join('') + `H${x(to).toFixed(1)}`;

  const active = hoverDay === null ? null : Math.min(to, Math.max(from, hoverDay));
  const shown = active === null ? null : points.filter((p) => p.day <= active).pop();

  const onPointer = (e) => {
    const rect = e.currentTarget.getBoundingClientRect();
    const px = ((e.clientX - rect.left) / Math.max(1, rect.width)) * W;
    setHoverDay(Math.round(from + ((px - BOX.left) / (W - BOX.left - BOX.right)) * (to - from)));
  };
  const onKey = (e) => {
    const delta = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
    if (!delta) return;
    e.preventDefault();
    setHoverDay((active ?? to) + delta);
  };

  return (
    <div className="fuel-chart">
      <div className="fuel-chart-head">
        <span>Zmiany cen maksymalnych (zł/l)</span>
        <span className="fuel-chart-ranges">
          {RANGES.map((r) => (
            <button key={r.days} type="button" aria-pressed={r.days === days} onClick={() => { setDays(r.days); setHoverDay(null); }}>{r.label}</button>
          ))}
        </span>
      </div>
      <div className="fuel-chart-readout" aria-live="polite">
        <span>{shown ? formatDay(isoDay(active)) : 'Dziś i wcześniej'}</span>
        {FUELS.map((f) => (
          <span key={f.key}>
            <i style={{ background: f.color }} aria-hidden="true" />
            {f.label}
            {shown && <strong>{` ${formatPrice(shown[f.key])}`}</strong>}
          </span>
        ))}
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" tabIndex={0} aria-label="Wykres cen maksymalnych paliw. Strzałki w lewo i w prawo zmieniają dzień."
        onPointerMove={onPointer} onPointerDown={onPointer} onPointerLeave={() => setHoverDay(null)} onKeyDown={onKey} onBlur={() => setHoverDay(null)}>
        {ticks.map((v) => (
          <g key={v}>
            <line className="fuel-chart-grid" x1={BOX.left} x2={W - BOX.right} y1={y(v)} y2={y(v)} />
            <text x={BOX.left - 5} y={y(v) + 3} textAnchor="end">{formatPrice(v)}</text>
          </g>
        ))}
        <text x={BOX.left} y={H - 5}>{formatDay(isoDay(from))}</text>
        <text x={W - BOX.right} y={H - 5} textAnchor="end">{formatDay(isoDay(to))}</text>
        {shown && <line className="fuel-chart-cross" x1={x(active)} x2={x(active)} y1={BOX.top} y2={H - BOX.bottom} />}
        {FUELS.map((f) => <path key={f.key} d={path(f.key)} fill="none" stroke={f.color} strokeWidth="2" strokeLinejoin="round" />)}
        {shown && FUELS.map((f) => <circle key={f.key} className="fuel-chart-dot" cx={x(active)} cy={y(shown[f.key])} r="4" fill={f.color} />)}
      </svg>
      <details className="fuel-chart-table">
        <summary>Tabela zmian</summary>
        <div>
          <table>
            <thead><tr><th>Od dnia</th>{FUELS.map((f) => <th key={f.key}>{f.label}</th>)}</tr></thead>
            <tbody>
              {[...points].reverse().map((p) => (
                <tr key={p.day}><td>{formatDay(p.valid_from)}</td>{FUELS.map((f) => <td key={f.key}>{formatPrice(p[f.key])}</td>)}</tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </div>
  );
}
