import { useEffect, useState } from 'react';
import { apiJson } from '../../core/api.js';
import { EVENTS } from '../../core/events.js';
import { localDateString } from '../../core/local-date.js';
import { getActiveProfileId } from '../auth/session.js';
import { formatTripDuration } from '../playback/trips-journal.jsx';
import { initStatsModal, StatsModalFrame } from './stats-modal.jsx';
import { useProfiles } from './use-profiles.js';

const NEW_COLOR = '#d95926';
const KNOWN_COLOR = '#3987e5';
const H = 170;
const BOX = { left: 38, right: 4, top: 8, bottom: 20 };

const km = (v, digits = 0) => `${Number(v || 0).toLocaleString('pl-PL', { minimumFractionDigits: digits, maximumFractionDigits: digits })} km`;
const parseDay = (iso) => { const [y, m, d] = iso.split('-').map(Number); return new Date(y, m - 1, d); };

/** Pierwszy dzień okresu przesuniętego o `delta` miesięcy lub lat. */
export function shiftPeriod(period, iso, delta) {
  const d = parseDay(iso);
  return localDateString(period === 'year' ? new Date(d.getFullYear() + delta, 0, 1) : new Date(d.getFullYear(), d.getMonth() + delta, 1));
}

export function periodTitle(period, iso) {
  const d = parseDay(iso);
  return period === 'year' ? String(d.getFullYear()) : d.toLocaleDateString('pl-PL', { month: 'long', year: 'numeric' });
}

/** Zmiana w procentach względem poprzedniego okresu; bez punktu odniesienia zwraca pusty tekst. */
export function changeText(current, previous) {
  if (!(previous > 0)) return '';
  const pct = Math.round(((current - previous) / previous) * 100);
  if (pct === 0) return 'bez zmian';
  return `${pct > 0 ? '+' : '−'}${Math.abs(pct)}%`;
}

function niceStep(max) {
  const raw = Math.max(1, max) / 3;
  const base = 10 ** Math.floor(Math.log10(raw));
  return [1, 2, 5, 10].map((m) => m * base).find((s) => s >= raw);
}

function bucketName(period, iso) {
  return parseDay(iso).toLocaleDateString('pl-PL', period === 'year' ? { month: 'long' } : { day: 'numeric', month: 'long' });
}

function DistanceBars({ period, buckets }) {
  const [active, setActive] = useState(null);
  const W = window.innerWidth < 600 ? 340 : 600; // napisy w SVG skalują się razem z wykresem
  const step = niceStep(Math.max(...buckets.map((b) => b.distance_km)));
  const top = step * Math.max(1, Math.ceil(Math.max(...buckets.map((b) => b.distance_km)) / step));
  const slot = (W - BOX.left - BOX.right) / buckets.length;
  const bar = Math.min(24, slot - 2);
  const y = (v) => BOX.top + (1 - v / top) * (H - BOX.top - BOX.bottom);
  const label = (b, i) => {
    if (period === 'year') return parseDay(b.start).toLocaleDateString('pl-PL', { month: 'short' });
    return i === 0 || (i + 1) % 5 === 0 ? String(i + 1) : '';
  };
  const shown = active === null ? null : buckets[active];
  const ticks = [];
  for (let v = 0; v <= top + step / 2; v += step) ticks.push(v);

  return (
    <div className="summary-chart">
      <div className="fuel-chart-readout" aria-live="polite">
        <span>{shown ? bucketName(period, shown.start) : period === 'year' ? 'Miesiące' : 'Dni'}</span>
        <span><i style={{ background: NEW_COLOR }} aria-hidden="true" />nowe drogi{shown && <strong>{` ${km(shown.new_roads_km, 1)}`}</strong>}</span>
        <span><i style={{ background: KNOWN_COLOR }} aria-hidden="true" />znane drogi{shown && <strong>{` ${km(shown.distance_km - shown.new_roads_km, 1)}`}</strong>}</span>
      </div>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Wykres słupkowy przejechanych kilometrów" onPointerLeave={() => setActive(null)}>
        {ticks.map((v) => (
          <g key={v}>
            <line className="fuel-chart-grid" x1={BOX.left} x2={W - BOX.right} y1={y(v)} y2={y(v)} />
            <text x={BOX.left - 5} y={y(v) + 3} textAnchor="end">{v.toLocaleString('pl-PL')}</text>
          </g>
        ))}
        {buckets.map((b, i) => {
          const x = BOX.left + i * slot + (slot - bar) / 2;
          const newTop = y(b.new_roads_km);
          const known = y(b.new_roads_km) - y(b.distance_km);
          const gap = b.new_roads_km > 0 && known > 3 ? 2 : 0;
          return (
            <g key={b.start} opacity={active === null || active === i ? 1 : 0.45}>
              {b.new_roads_km > 0 && <rect x={x} width={bar} y={newTop} height={y(0) - newTop} rx={known > 0.5 ? 0 : 3} fill={NEW_COLOR} />}
              {known > 0.5 && <rect x={x} width={bar} y={y(b.distance_km)} height={known - gap} rx="3" fill={KNOWN_COLOR} />}
              <text x={x + bar / 2} y={H - 5} textAnchor="middle">{label(b, i)}</text>
              <rect x={BOX.left + i * slot} width={slot} y={BOX.top} height={H - BOX.top - BOX.bottom} fill="transparent" onPointerEnter={() => setActive(i)} onPointerDown={() => setActive(i)} />
            </g>
          );
        })}
      </svg>
      <details className="fuel-chart-table">
        <summary>Tabela</summary>
        <div>
          <table>
            <thead><tr><th>{period === 'year' ? 'Miesiąc' : 'Dzień'}</th><th>Dystans</th><th>Nowe drogi</th></tr></thead>
            <tbody>
              {buckets.filter((b) => b.distance_km > 0).map((b) => (
                <tr key={b.start}><td>{bucketName(period, b.start)}</td><td>{km(b.distance_km, 1)}</td><td>{km(b.new_roads_km, 1)}</td></tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </div>
  );
}

function Tile({ label, value, current, previous }) {
  return <div><span>{label}</span><strong>{value}</strong><em>{changeText(current, previous)}</em></div>;
}

export function SummaryView({ data }) {
  const { period, current: c, previous: p, longest_trip: longest } = data;
  const previousName = period === 'year' ? 'poprzedniego roku' : 'poprzedniego miesiąca';
  const compared = data.partial ? `tej samej części ${previousName}` : previousName;
  if (!c.trips) return <div className="saved-empty-hint">Brak przejazdów w tym okresie.</div>;
  return (
    <>
      <div className="stats-tiles summary-tiles">
        <Tile label="Dystans" value={km(c.distance_km)} current={c.distance_km} previous={p.distance_km} />
        <Tile label="Nowe drogi" value={km(c.new_roads_km)} current={c.new_roads_km} previous={p.new_roads_km} />
        <Tile label="Przejazdy" value={c.trips} current={c.trips} previous={p.trips} />
        <Tile label="Czas jazdy" value={formatTripDuration(c.duration_s)} current={c.duration_s} previous={p.duration_s} />
        <Tile label="Dni z jazdą" value={c.active_days} current={c.active_days} previous={p.active_days} />
        <Tile label="Maks. prędkość" value={`${Math.round(c.max_speed_kmh)} km/h`} />
      </div>
      <div className="stats-note">
        {p.trips ? `Zmiana względem ${compared} (${km(p.distance_km)}, ${p.trips} przejazdów).` : `Brak przejazdów z ${compared} do porównania.`}
      </div>
      <DistanceBars period={period} buckets={data.buckets} />
      {longest && (
        <div className="stats-note summary-longest">
          Najdłuższy przejazd: <strong>{km(longest.distance_km, 1)}</strong>
          {`, ${new Date(longest.start_time).toLocaleDateString('pl-PL')}, ${formatTripDuration((new Date(longest.end_time) - new Date(longest.start_time)) / 1000)}, ${longest.profile_name}`}
        </div>
      )}
    </>
  );
}

export function PeriodSummary({ id, onClose }) {
  const profiles = useProfiles();
  const today = localDateString();
  const [query, setQuery] = useState(() => ({ period: 'month', date: shiftPeriod('month', today, 0), profileId: getActiveProfileId() || '' }));
  const [result, setResult] = useState({});

  useEffect(() => {
    let live = true;
    setResult({});
    const params = new URLSearchParams({ period: query.period, date: query.date });
    if (query.profileId) params.set('profile_id', query.profileId);
    apiJson(`/api/trips/summary?${params}`)
      .then((data) => { if (live) setResult({ data }); })
      .catch((err) => { if (live) setResult({ error: err?.message || 'Nie udało się obliczyć podsumowania.' }); });
    return () => { live = false; };
  }, [query]);

  const move = (delta) => setQuery({ ...query, date: shiftPeriod(query.period, query.date, delta) });
  const next = shiftPeriod(query.period, query.date, 1);
  return (
    <StatsModalFrame id={id} title="Podsumowanie" subtitle="Miesiąc lub rok w liczbach, w porównaniu z poprzednim" onClose={onClose}>
      <div className="summary-toolbar">
        <span className="fuel-chart-ranges">
          {[['month', 'Miesiąc'], ['year', 'Rok']].map(([key, text]) => (
            <button key={key} type="button" aria-pressed={query.period === key}
              onClick={() => setQuery({ ...query, period: key, date: shiftPeriod(key, key === 'month' && query.date.slice(0, 4) === today.slice(0, 4) ? today : query.date, 0) })}>{text}</button>
          ))}
        </span>
        <span className="summary-nav">
          <button type="button" className="discovery-btn" aria-label="Poprzedni okres" onClick={() => move(-1)}>‹</button>
          <strong>{periodTitle(query.period, query.date)}</strong>
          <button type="button" className="discovery-btn" aria-label="Następny okres" disabled={next > today} onClick={() => move(1)}>›</button>
        </span>
        {profiles?.length > 1 && (
          <select className="settings-dark-input" aria-label="Profil" value={query.profileId} onChange={(e) => setQuery({ ...query, profileId: e.target.value })}>
            <option value="">Wszystkie profile</option>
            {profiles.map((p) => <option key={p.profile_id} value={p.profile_id}>{p.name}</option>)}
          </select>
        )}
      </div>
      {result.error && <div className="refuel-error" role="alert">{result.error}</div>}
      {!result.data && !result.error && <div className="stats-note">Liczenie…</div>}
      {result.data && <SummaryView data={result.data} />}
    </StatsModalFrame>
  );
}

export const initPeriodSummary = () => initStatsModal('period-summary-modal', EVENTS.SUMMARY_OPEN, PeriodSummary);
