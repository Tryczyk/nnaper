import { apiJson } from '../../core/api.js';
import { setModalOpen, showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { localDateString } from '../../core/local-date.js';
import { renderInto } from '../../core/react-root.jsx';
import { getActiveProfileId, isAuthenticated } from '../auth/session.js';
import { tripFuelCost } from '../stats/trip-cost.js';

export function formatTripDuration(seconds) {
  const s = Math.max(0, Math.round(Number(seconds) || 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (h > 0) return `${h} h ${m} min`;
  return `${Math.max(1, m)} min`;
}

const isValidDate = (d) => !Number.isNaN(d.getTime());
const formatClock = (d) => (isValidDate(d) ? d.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' }) : '');

const formatCost = (pln) => `${pln.toLocaleString('pl-PL', { minimumFractionDigits: 2, maximumFractionDigits: 2 })} zł`;

function TripCard({ trip, cost, onZoom, onReplay, onDelete }) {
  const start = new Date(trip.start_time);
  const date = isValidDate(start) ? start.toLocaleDateString('pl-PL') : trip.start_time;
  return (
    <div className="trip-card">
      <div className="trip-card-top">
        <div>
          <div className="trip-card-date">{`${date} · ${formatClock(start)} – ${formatClock(new Date(trip.end_time))}`}</div>
          <div className="trip-card-sub">{`${trip.profile_name || 'Profil'} · ${trip.epochs_count || 0} epok`}</div>
        </div>
        <div className="trip-card-distance">{`${Number(trip.distance_km || 0).toFixed(2)} km`}</div>
      </div>
      <div className="trip-card-metrics">
        <span>Czas: <strong>{formatTripDuration(trip.duration_s)}</strong></span>
        <span>Śr.: <strong>{`${Number(trip.avg_speed_kmh || 0).toFixed(1)} km/h`}</strong></span>
        <span>Maks.: <strong>{`${Number(trip.max_speed_kmh || 0).toFixed(1)} km/h`}</strong></span>
        {cost !== null && <span title="Szacunek z dziennika tankowań">Paliwo: <strong>{`ok. ${formatCost(cost)}`}</strong></span>}
      </div>
      <div className="trip-card-actions">
        <button type="button" className="discovery-btn btn-trip-zoom" onClick={() => onZoom(trip)}>Pokaż na mapie</button>
        <button type="button" className="discovery-btn btn-trip-replay" onClick={() => onReplay(trip)}>Replay trasy</button>
        <button type="button" className="discovery-btn btn-trip-delete" onClick={() => onDelete(trip)}>Usuń</button>
      </div>
    </div>
  );
}

function DateFilter({ id, label, value, onChange }) {
  return (
    <label className="trips-filter-field">
      <span>{label}</span>
      <input type="date" id={id} className="settings-dark-input" value={value} onChange={(e) => onChange(e.target.value)} />
    </label>
  );
}

function TripsJournal({ from, to, summary, trips, fuelLogs, onFilter, onRefresh, onClose, ...cardActions }) {
  const costs = (trips || []).map((trip) => tripFuelCost(trip, fuelLogs[trip.profile_id]));
  const totalCost = costs.reduce((sum, c) => sum + (c || 0), 0);
  return (
    <div className="export-modal trips-modal-dialog" role="dialog" aria-modal="true" aria-labelledby="trips-modal-title">
      <div className="settings-modal-header">
        <div>
          <h3 id="trips-modal-title" className="settings-modal-title">Dziennik podróży</h3>
          <p className="settings-modal-subtitle">Automatycznie wykryte przejazdy na podstawie przerw GPS (&ge; 15 min)</p>
        </div>
        <button type="button" id="btn-close-trips-modal" className="export-close-btn" aria-label="Zamknij" onClick={onClose}>&times;</button>
      </div>
      <div className="trips-toolbar">
        <DateFilter id="trips-filter-from" label="Od:" value={from} onChange={(v) => onFilter({ from: v })} />
        <DateFilter id="trips-filter-to" label="Do:" value={to} onChange={(v) => onFilter({ to: v })} />
        <button type="button" id="btn-trips-refresh" className="discovery-btn" onClick={onRefresh}>Odśwież</button>
      </div>
      <div id="trips-journal-summary" className="trips-journal-summary">{totalCost > 0 ? `${summary} · paliwo ok. ${formatCost(totalCost)}` : summary}</div>
      <div id="trips-journal-list" className="trips-journal-list">
        {trips?.length === 0 && <div className="saved-empty-hint">Brak przejazdów w wybranym zakresie.</div>}
        {trips?.map((trip, idx) => <TripCard key={trip.trip_id || idx} trip={trip} cost={costs[idx]} {...cardActions} />)}
      </div>
    </div>
  );
}

export function initTripsJournal(map) {
  const modal = document.createElement('div');
  modal.id = 'trips-journal-modal';
  modal.className = 'export-modal-backdrop';
  modal.style.display = 'none';
  modal.setAttribute('aria-hidden', 'true');
  document.body.appendChild(modal);

  // trips: null = jeszcze nie wczytano, [] = brak wyników
  let state = { from: '', to: '', summary: '', trips: null, fuelLogs: {} };
  let loadSeq = 0;

  function update(patch) {
    state = { ...state, ...patch };
    renderInto(modal, (
      <TripsJournal
        {...state}
        onFilter={(filter) => { update(filter); loadTrips(); }}
        onRefresh={loadTrips}
        onClose={closeModal}
        onZoom={zoomToTrip}
        onReplay={replayTrip}
        onDelete={deleteTrip}
      />
    ));
  }

  function closeModal() {
    setModalOpen(modal, false);
  }

  async function loadTrips() {
    const seq = ++loadSeq;
    if (!isAuthenticated()) {
      update({ summary: 'Wymagane logowanie.', trips: null });
      return;
    }
    update({ summary: 'Wykrywanie przejazdów...', trips: null });

    const params = new URLSearchParams({ limit: '60' });
    const pid = getActiveProfileId();
    if (pid) params.set('profile_id', pid);
    if (state.from) params.set('from', state.from);
    if (state.to) params.set('to', state.to);

    try {
      const data = await apiJson(`/api/trips?${params.toString()}`, { method: 'GET' });
      if (seq !== loadSeq) return;
      const trips = Array.isArray(data?.trips) ? data.trips : [];
      const totalKm = trips.reduce((acc, tr) => acc + (Number(tr.distance_km) || 0), 0);
      update({ trips, summary: `Wykryto: ${data?.total ?? trips.length} przejazdów (${totalKm.toFixed(1)} km na liście)` });
      loadFuelLogs(trips, seq);
    } catch (err) {
      if (seq === loadSeq) update({ summary: err?.message || 'Błąd ładowania dziennika podróży.' });
    }
  }

  // Koszty dochodzą po liście: brak dziennika tankowań lub błąd nie blokuje przejazdów.
  async function loadFuelLogs(trips, seq) {
    const ids = [...new Set(trips.map((t) => t.profile_id).filter(Boolean))];
    const logs = await Promise.all(ids.map((id) => apiJson(`/api/refuels?profile_id=${encodeURIComponent(id)}`).catch(() => null)));
    if (seq === loadSeq) update({ fuelLogs: Object.fromEntries(ids.map((id, i) => [id, logs[i]])) });
  }

  function zoomToTrip({ bbox }) {
    if (!map || !Array.isArray(bbox) || bbox.length !== 4) return;
    closeModal();
    try {
      map.fitBounds([[bbox[0], bbox[1]], [bbox[2], bbox[3]]], { padding: 70, maxZoom: 15, duration: 700 });
    } catch {}
  }

  function replayTrip(tr) {
    closeModal();
    events.emit(EVENTS.PLAYBACK_OPEN, {
      day: tr.day || localDateString(tr.start_time),
      startTime: tr.start_time,
      endTime: tr.end_time
    });
  }

  async function deleteTrip(tr) {
    try {
      await apiJson('/api/trips', {
        method: 'DELETE',
        json: { profile_id: tr.profile_id, start_time: tr.start_time, end_time: tr.end_time }
      });
      showToast('Usunięto przejazd z bazy.');
      events.emit(EVENTS.EPOCHS_DELETED);
      events.emit(EVENTS.TRACKS_UPDATED);
      await loadTrips();
    } catch (err) {
      showToast(err?.message || 'Nie udało się usunąć przejazdu.');
    }
  }

  function openModal() {
    setModalOpen(modal, true);
    loadTrips();
  }

  update({});
  modal.addEventListener('click', (e) => { if (e.target === modal) closeModal(); });
  events.on(EVENTS.TRIPS_OPEN, openModal);

  return { open: openModal, close: closeModal, reload: loadTrips };
}
