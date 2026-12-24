import { useEffect, useState } from 'react';
import { apiJson } from '../../core/api.js';
import { EVENTS } from '../../core/events.js';
import { initStatsModal, StatsModalFrame } from './stats-modal.jsx';

const LABELS = {
  distance_km: ['Przejechane kilometry', 'km'],
  roads_km: ['Odkryte drogi', 'km'],
  best_day_km: ['Najdłuższy dzień', 'km'],
  communes: ['Odwiedzone gminy', ''],
  counties: ['Odwiedzone powiaty', ''],
  voivodeships: ['Odwiedzone województwa', ''],
  drive_streak: ['Dni jazdy z rzędu', 'dni'],
  new_road_streak: ['Dni z nową drogą z rzędu', 'dni']
};
const STEP_NAMES = { 40075: 'dookoła Ziemi', 384400: 'na Księżyc' };
const SHOWN_REGIONS = 5;

const num = (v) => Math.floor(v).toLocaleString('pl-PL');
const stepText = (step, unit) => `${num(step)}${unit ? ` ${unit}` : ''}${STEP_NAMES[step] ? ` (${STEP_NAMES[step]})` : ''}`;

function Progress({ value, max, label }) {
  return (
    <div className="badge-progress" role="progressbar" aria-label={label} aria-valuemin={0} aria-valuemax={max} aria-valuenow={Math.min(max, Math.floor(value))}>
      <i style={{ width: `${Math.min(100, (value / max) * 100)}%` }} />
    </div>
  );
}

function BadgeCard({ badge }) {
  const [name, unit] = LABELS[badge.key] || [badge.key, ''];
  const best = badge.reached.at(-1);
  return (
    <li className={best ? 'is-earned' : ''}>
      <div className="badge-head">
        <span>{name}</span>
        <strong>{`${num(badge.value)}${unit ? ` ${unit}` : ''}`}</strong>
      </div>
      {badge.goal ? <Progress value={badge.value} max={badge.goal} label={name} /> : null}
      <div className="stats-note">
        {best ? `Zdobyte: ${stepText(best, unit)}. ` : ''}
        {badge.goal ? `Następna: ${stepText(badge.goal, unit)}` : 'Wszystkie progi zdobyte'}
      </div>
    </li>
  );
}

function StreakTile({ label, streak }) {
  return (
    <div>
      <span>{label}</span>
      <strong>{`${streak.current} ${streak.current === 1 ? 'dzień' : 'dni'}`}</strong>
      <em>{streak.longest ? `rekord ${streak.longest}, do ${new Date(`${streak.longest_until}T12:00:00`).toLocaleDateString('pl-PL')}` : 'jeszcze bez serii'}</em>
    </div>
  );
}

function Regions({ regions }) {
  const [all, setAll] = useState(false);
  if (!regions.length) return null;
  return (
    <>
      <strong className="badge-section">Wszystkie powiaty województwa</strong>
      <ul className="badge-regions">
        {(all ? regions : regions.slice(0, SHOWN_REGIONS)).map((r) => (
          <li key={r.name} className={r.visited >= r.total ? 'is-earned' : ''}>
            <div className="badge-head"><span>{r.name}</span><strong>{`${r.visited} z ${r.total}`}</strong></div>
            <Progress value={r.visited} max={r.total} label={r.name} />
          </li>
        ))}
      </ul>
      {regions.length > SHOWN_REGIONS && (
        <button type="button" className="stats-link" onClick={() => setAll(!all)}>{all ? 'Pokaż mniej' : `Pokaż wszystkie (${regions.length})`}</button>
      )}
    </>
  );
}

export function BadgesView({ data }) {
  return (
    <>
      <div className="stats-tiles">
        <StreakTile label="Seria dni z jazdą" streak={data.drive_streak} />
        <StreakTile label="Seria dni z nową drogą" streak={data.new_roads_streak} />
      </div>
      {data.map_indexing && <div className="stats-note">Trwa przeliczanie granic na mapie. Gminy i powiaty pojawią się później.</div>}
      {!data.map_indexing && !data.has_admin_units && <div className="stats-note">Mapa nie ma jeszcze granic gmin i powiatów, więc tych odznak nie widać.</div>}
      <ul className="badge-grid">{data.badges.map((b) => <BadgeCard key={b.key} badge={b} />)}</ul>
      <Regions regions={data.regions} />
    </>
  );
}

export function Badges({ id, onClose }) {
  const [result, setResult] = useState({});
  useEffect(() => {
    let live = true;
    apiJson('/api/stats/badges')
      .then((data) => { if (live) setResult({ data }); })
      .catch((err) => { if (live) setResult({ error: err?.message || 'Nie udało się obliczyć odznak.' }); });
    return () => { live = false; };
  }, []);
  return (
    <StatsModalFrame id={id} title="Odznaki i serie" subtitle="Całe konto, wszystkie profile razem" onClose={onClose}>
      {result.error && <div className="refuel-error" role="alert">{result.error}</div>}
      {!result.data && !result.error && <div className="stats-note">Liczenie…</div>}
      {result.data && <BadgesView data={result.data} />}
    </StatsModalFrame>
  );
}

export const initBadges = () => initStatsModal('badges-modal', EVENTS.BADGES_OPEN, Badges);
