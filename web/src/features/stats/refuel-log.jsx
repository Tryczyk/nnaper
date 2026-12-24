import { useCallback, useEffect, useRef, useState } from 'react';
import { apiJson } from '../../core/api.js';
import { showToast } from '../../core/dom.js';
import { EVENTS } from '../../core/events.js';
import { localDateString } from '../../core/local-date.js';
import { readJSON, writeJSON } from '../../core/storage.js';
import { getActiveProfileId } from '../auth/session.js';
import { initStatsModal, StatsModalFrame } from './stats-modal.jsx';
import { useProfiles } from './use-profiles.js';

const FUEL_LABELS = { pb95: 'Pb95', pb98: 'Pb98', diesel: 'Diesel (ON)', lpg: 'LPG' };
const SOURCE_LABELS = { odometer: 'z licznika', gps: 'z nagranych przejazdów', mixed: 'z licznika i przejazdów' };

const num = (v, digits) => Number(v || 0).toLocaleString('pl-PL', { minimumFractionDigits: digits, maximumFractionDigits: digits });

function nowForInput() {
  const d = new Date();
  return `${localDateString(d)}T${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}

/** Zamienia pola formularza na treść żądania. Puste pole licznika to brak odczytu, nie zero. */
export function refuelPayload(form, profileId) {
  return {
    profile_id: profileId,
    refueled_at: new Date(form.at).toISOString(),
    fuel_type: form.fuel,
    liters: Number(form.liters),
    cost_pln: Number(form.cost),
    odometer_km: form.odometer === '' ? null : Number(form.odometer),
    full_tank: form.full,
    note: form.note
  };
}

function RefuelForm({ profileId, lastFuel, onSaved }) {
  const empty = () => ({ at: nowForInput(), fuel: lastFuel, liters: '', cost: '', odometer: '', full: true, note: '' });
  const [form, setForm] = useState(empty);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const field = (name) => ({ value: form[name], onChange: (e) => setForm({ ...form, [name]: e.target.value }) });
  const perLiter = Number(form.liters) > 0 && Number(form.cost) > 0 ? Number(form.cost) / Number(form.liters) : null;

  async function submit(e) {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await apiJson('/api/refuels', { method: 'POST', json: refuelPayload(form, profileId) });
      setForm({ ...empty(), fuel: form.fuel });
      showToast('Zapisano tankowanie.');
      await onSaved();
    } catch (err) {
      setError(err?.message || 'Nie udało się zapisać tankowania.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="refuel-form" onSubmit={submit}>
      <label>Data i godzina<input type="datetime-local" className="settings-dark-input" required {...field('at')} /></label>
      <label>Paliwo
        <select className="settings-dark-input" {...field('fuel')}>
          {Object.entries(FUEL_LABELS).map(([key, label]) => <option key={key} value={key}>{label}</option>)}
        </select>
      </label>
      <label>Litry<input type="number" name="liters" className="settings-dark-input" min="0.1" max="2000" step="0.01" required {...field('liters')} /></label>
      <label>Koszt (zł)<input type="number" name="cost" className="settings-dark-input" min="0" max="50000" step="0.01" required {...field('cost')} /></label>
      <label>Licznik (km)<input type="number" name="odometer" className="settings-dark-input" min="0" max="5000000" step="0.1" placeholder="opcjonalnie" {...field('odometer')} /></label>
      <label>Notatka<input type="text" className="settings-dark-input" maxLength={200} placeholder="opcjonalnie" {...field('note')} /></label>
      <label className="refuel-full">
        <input type="checkbox" checked={form.full} onChange={(e) => setForm({ ...form, full: e.target.checked })} />
        Do pełna
      </label>
      <div className="refuel-submit">
        {perLiter && <span>{`${num(perLiter, 2)} zł/l`}</span>}
        <button type="submit" className="discovery-btn discovery-btn-primary" disabled={busy}>Dodaj tankowanie</button>
      </div>
      {error && <div className="refuel-error" role="alert">{error}</div>}
    </form>
  );
}

function RefuelCard({ refuel, onDelete }) {
  const { measured } = refuel;
  return (
    <div className="trip-card">
      <div className="trip-card-top">
        <div>
          <div className="trip-card-date">{new Date(refuel.refueled_at).toLocaleString('pl-PL', { dateStyle: 'short', timeStyle: 'short' })}</div>
          <div className="trip-card-sub">
            {[FUEL_LABELS[refuel.fuel_type], refuel.full_tank ? 'do pełna' : 'dolewka', refuel.odometer_km !== null && `${num(refuel.odometer_km, 0)} km`, refuel.note].filter(Boolean).join(' · ')}
          </div>
        </div>
        <div className="trip-card-distance">{`${num(refuel.cost_pln, 2)} zł`}</div>
      </div>
      <div className="trip-card-metrics">
        <span>Litry: <strong>{num(refuel.liters, 2)}</strong></span>
        <span>Cena: <strong>{`${num(refuel.cost_pln / refuel.liters, 2)} zł/l`}</strong></span>
        {measured && <span>Spalanie: <strong>{`${num(measured.liters_per_100km, 1)} l/100 km`}</strong></span>}
        {measured && <span>{`${num(measured.distance_km, 0)} km ${SOURCE_LABELS[measured.distance_source]}`}</span>}
      </div>
      <div className="trip-card-actions">
        <button type="button" className="discovery-btn btn-trip-delete" onClick={() => onDelete(refuel)}>Usuń</button>
      </div>
    </div>
  );
}

function RefuelTotals({ data }) {
  const { measured } = data;
  const useInCalculator = () => {
    writeJSON('nnaper_fuel_calc', { ...readJSON('nnaper_fuel_calc', {}), burn: Math.round(measured.liters_per_100km * 10) / 10 });
    showToast('Kalkulator trasy użyje tego spalania.');
  };
  return (
    <>
      <div className="stats-tiles">
        <div><span>Wydano</span><strong>{`${num(data.total_cost, 0)} zł`}</strong></div>
        <div><span>Zatankowano</span><strong>{`${num(data.total_liters, 0)} l`}</strong></div>
        <div><span>Spalanie</span><strong>{measured ? `${num(measured.liters_per_100km, 1)} l/100 km` : '–'}</strong></div>
        <div><span>Koszt 1 km</span><strong>{measured ? `${num(measured.cost_per_km, 2)} zł` : '–'}</strong></div>
      </div>
      <div className="stats-note">
        {measured
          ? `Policzone na ${num(measured.distance_km, 0)} km (${SOURCE_LABELS[measured.distance_source]}). Nienagrane przejazdy zawyżają spalanie, dlatego stan licznika daje dokładniejszy wynik.`
          : 'Spalanie pojawi się po dwóch tankowaniach do pełna i co najmniej 20 km między nimi.'}
        {measured && <> <button type="button" className="stats-link" onClick={useInCalculator}>Użyj w kalkulatorze trasy</button></>}
      </div>
    </>
  );
}

export function RefuelLog({ id, onClose }) {
  const profiles = useProfiles();
  const [chosenId, setProfileId] = useState(getActiveProfileId);
  const profileId = chosenId || profiles?.[0]?.profile_id || '';
  const [data, setData] = useState(null);
  const [error, setError] = useState('');
  const seq = useRef(0);

  const load = useCallback(async () => {
    if (!profileId) return;
    const mine = ++seq.current;
    try {
      const next = await apiJson(`/api/refuels?profile_id=${encodeURIComponent(profileId)}`);
      if (mine !== seq.current) return;
      setData(next);
      setError('');
    } catch (err) {
      if (mine === seq.current) setError(err?.message || 'Nie udało się pobrać tankowań.');
    }
  }, [profileId]);

  useEffect(() => {
    load();
    return () => { seq.current += 1; };
  }, [load]);

  async function remove(refuel) {
    if (!window.confirm('Usunąć to tankowanie?')) return;
    try {
      await apiJson(`/api/refuels/${encodeURIComponent(refuel.refuel_id)}`, { method: 'DELETE' });
      await load();
    } catch (err) {
      showToast(err?.message || 'Nie udało się usunąć tankowania.');
    }
  }

  return (
    <StatsModalFrame id={id} title="Dziennik tankowań" subtitle="Spalanie i koszt kilometra od pełna do pełna" onClose={onClose}>
      {!profileId && profiles && <div className="stats-note">Najpierw utwórz profil w panelu konta.</div>}
      {profiles?.length > 1 && (
        <label className="trips-filter-field">Profil
          <select className="settings-dark-input" value={profileId} onChange={(e) => { setData(null); setProfileId(e.target.value); }}>
            {profiles.map((p) => <option key={p.profile_id} value={p.profile_id}>{p.name}</option>)}
          </select>
        </label>
      )}
      {error && <div className="refuel-error" role="alert">{error}</div>}
      {profileId && !data && !error && <div className="stats-note">Wczytywanie…</div>}
      {data && (
        <>
          {data.refuels.length > 0 && <RefuelTotals data={data} />}
          <RefuelForm key={profileId} profileId={profileId} lastFuel={data.refuels[0]?.fuel_type || 'pb95'} onSaved={load} />
          {data.refuels.length === 0 && <div className="saved-empty-hint">Brak zapisanych tankowań.</div>}
          {data.refuels.map((r) => <RefuelCard key={r.refuel_id} refuel={r} onDelete={remove} />)}
        </>
      )}
    </StatsModalFrame>
  );
}

export const initRefuelLog = () => initStatsModal('refuel-log-modal', EVENTS.REFUELS_OPEN, RefuelLog);
