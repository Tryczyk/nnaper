import { useCallback, useEffect, useRef, useState } from 'react';
import { apiJson } from '../../core/api.js';
import { downloadBlob, showToast } from '../../core/dom.js';
import { EVENTS } from '../../core/events.js';
import { localDateString } from '../../core/local-date.js';
import { readJSON, writeJSON } from '../../core/storage.js';
import { getActiveProfileId } from '../auth/session.js';
import { initStatsModal, StatsModalFrame } from './stats-modal.jsx';
import { useProfiles } from './use-profiles.js';

const FUEL_LABELS = { pb95: 'Pb95', pb98: 'Pb98', diesel: 'Diesel (ON)', lpg: 'LPG' };
const SOURCE_LABELS = { odometer: 'z licznika', gps: 'z nagranych przejazdów', mixed: 'z licznika i przejazdów' };

const num = (v, digits) => Number(v || 0).toLocaleString('pl-PL', { minimumFractionDigits: digits, maximumFractionDigits: digits });

function dateForInput(d = new Date()) {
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

const CSV_HEADER = ['Data', 'Godzina', 'Paliwo', 'Litry', 'Koszt (zł)', 'Cena (zł/l)', 'Licznik (km)', 'Do pełna', 'Spalanie (l/100 km)', 'Dystans (km)', 'Notatka'];

/** Średnik i przecinek dziesiętny: tak polski Excel otwiera plik bez kreatora importu. */
export function refuelsCsv(refuels) {
  const dec = (v, digits) => (v === null || v === undefined ? '' : Number(v).toFixed(digits).replace('.', ','));
  const text = (v) => {
    const safe = /^[=+\-@\t\r]/.test(v) ? `'${v}` : v; // notatka nie może stać się formułą
    return /[";\r\n]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe;
  };
  const rows = [...refuels].reverse().map((r) => {
    const [date, time] = dateForInput(new Date(r.refueled_at)).split('T');
    return [
      date, time, FUEL_LABELS[r.fuel_type] || r.fuel_type, dec(r.liters, 2), dec(r.cost_pln, 2), dec(r.cost_pln / r.liters, 2),
      dec(r.odometer_km, 1), r.full_tank ? 'tak' : 'nie', dec(r.measured?.liters_per_100km, 2), dec(r.measured?.distance_km, 1), text(r.note || '')
    ].join(';');
  });
  return `\uFEFF${[CSV_HEADER.join(';'), ...rows].join('\r\n')}\r\n`;
}

const formFrom = (r) => ({
  at: dateForInput(new Date(r.refueled_at)), fuel: r.fuel_type, liters: String(r.liters), cost: String(r.cost_pln),
  odometer: r.odometer_km === null ? '' : String(r.odometer_km), full: r.full_tank, note: r.note || ''
});

function RefuelForm({ profileId, lastFuel, editing, onSaved, onCancel }) {
  const empty = () => ({ at: dateForInput(), fuel: lastFuel, liters: '', cost: '', odometer: '', full: true, note: '' });
  const [form, setForm] = useState(() => (editing ? formFrom(editing) : empty()));
  const formRef = useRef(null);
  useEffect(() => { if (editing) formRef.current?.scrollIntoView?.({ block: 'nearest' }); }, [editing]);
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
      const json = refuelPayload(form, profileId);
      if (editing) {
        // Pole ma dokładność do minuty: bez zmiany godziny zostaje zapisany czas co do sekundy.
        if (form.at === formFrom(editing).at) json.refueled_at = editing.refueled_at;
        await apiJson(`/api/refuels/${encodeURIComponent(editing.refuel_id)}`, { method: 'PUT', json });
      } else {
        await apiJson('/api/refuels', { method: 'POST', json });
        setForm({ ...empty(), fuel: form.fuel });
      }
      showToast(editing ? 'Zmieniono tankowanie.' : 'Zapisano tankowanie.');
      await onSaved();
    } catch (err) {
      setError(err?.message || 'Nie udało się zapisać tankowania.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <form ref={formRef} className="refuel-form" onSubmit={submit}>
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
        <button type="submit" className="discovery-btn discovery-btn-primary" disabled={busy}>{editing ? 'Zapisz zmiany' : 'Dodaj tankowanie'}</button>
        {editing && <button type="button" className="discovery-btn" onClick={onCancel}>Anuluj</button>}
      </div>
      {error && <div className="refuel-error" role="alert">{error}</div>}
    </form>
  );
}

function RefuelCard({ refuel, onEdit, onDelete }) {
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
        <button type="button" className="discovery-btn" onClick={() => onEdit(refuel)}>Edytuj</button>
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
  const [editing, setEditing] = useState(null);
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
      if (editing?.refuel_id === refuel.refuel_id) setEditing(null);
      await load();
    } catch (err) {
      showToast(err?.message || 'Nie udało się usunąć tankowania.');
    }
  }

  function exportCsv() {
    const name = (profiles?.find((p) => p.profile_id === profileId)?.name || 'profil').replace(/[^\p{L}\p{N}]+/gu, '_');
    downloadBlob(new Blob([refuelsCsv(data.refuels)], { type: 'text/csv;charset=utf-8' }), `tankowania_${name}_${localDateString(new Date())}.csv`);
  }

  return (
    <StatsModalFrame id={id} title="Dziennik tankowań" subtitle="Spalanie i koszt kilometra od pełna do pełna" onClose={onClose}>
      {!profileId && profiles && <div className="stats-note">Najpierw utwórz profil w panelu konta.</div>}
      {profiles?.length > 1 && (
        <label className="trips-filter-field">Profil
          <select className="settings-dark-input" value={profileId} onChange={(e) => { setData(null); setEditing(null); setProfileId(e.target.value); }}>
            {profiles.map((p) => <option key={p.profile_id} value={p.profile_id}>{p.name}</option>)}
          </select>
        </label>
      )}
      {error && <div className="refuel-error" role="alert">{error}</div>}
      {profileId && !data && !error && <div className="stats-note">Wczytywanie…</div>}
      {data && (
        <>
          {data.refuels.length > 0 && <RefuelTotals data={data} />}
          <RefuelForm
            key={editing?.refuel_id || profileId}
            profileId={profileId}
            lastFuel={data.refuels[0]?.fuel_type || 'pb95'}
            editing={editing}
            onSaved={() => { setEditing(null); return load(); }}
            onCancel={() => setEditing(null)}
          />
          {data.refuels.length > 0 && (
            <div className="refuel-list-head">
              <button type="button" className="discovery-btn" onClick={exportCsv}>Pobierz CSV</button>
            </div>
          )}
          {data.refuels.length === 0 && <div className="saved-empty-hint">Brak zapisanych tankowań.</div>}
          {data.refuels.map((r) => <RefuelCard key={r.refuel_id} refuel={r} onEdit={setEditing} onDelete={remove} />)}
        </>
      )}
    </StatsModalFrame>
  );
}

export const initRefuelLog = () => initStatsModal('refuel-log-modal', EVENTS.REFUELS_OPEN, RefuelLog);
