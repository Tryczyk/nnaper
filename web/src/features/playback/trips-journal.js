import { apiJson } from '../../core/api.js';
import { escapeHtml, setModalOpen, showToast } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { getActiveProfileId, isAuthenticated } from '../auth/session.js';

export function formatTripDuration(seconds) {
  const s = Math.max(0, Math.round(Number(seconds) || 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (h > 0) return `${h} h ${m} min`;
  return `${Math.max(1, m)} min`;
}

export function extractTripDayUTC(startIso) {
  const s = String(startIso || '');
  const m = s.match(/^(\d{4}-\d{2}-\d{2})/);
  return m ? m[1] : '';
}

export function initTripsJournal(map) {
  let modal = document.getElementById('trips-journal-modal');
  if (!modal) {
    modal = document.createElement('div');
    modal.id = 'trips-journal-modal';
    modal.className = 'export-modal-backdrop';
    modal.style.display = 'none';
    modal.setAttribute('aria-hidden', 'true');
    modal.innerHTML = `
      <div class="export-modal trips-modal-dialog" role="dialog" aria-modal="true" aria-labelledby="trips-modal-title">
        <div class="settings-modal-header">
          <div>
            <h3 id="trips-modal-title" class="settings-modal-title">Dziennik podróży</h3>
            <p class="settings-modal-subtitle">Automatycznie wykryte przejazdy na podstawie przerw GPS (&ge; 15 min)</p>
          </div>
          <button type="button" id="btn-close-trips-modal" class="export-close-btn" aria-label="Zamknij">&times;</button>
        </div>
        <div class="trips-toolbar">
          <label class="trips-filter-field">
            <span>Od:</span>
            <input type="date" id="trips-filter-from" class="settings-dark-input" />
          </label>
          <label class="trips-filter-field">
            <span>Do:</span>
            <input type="date" id="trips-filter-to" class="settings-dark-input" />
          </label>
          <button type="button" id="btn-trips-refresh" class="discovery-btn">Odśwież</button>
        </div>
        <div id="trips-journal-summary" class="trips-journal-summary"></div>
        <div id="trips-journal-list" class="trips-journal-list"></div>
      </div>
    `;
    document.body.appendChild(modal);
  }

  const fromInput = modal.querySelector('#trips-filter-from');
  const toInput = modal.querySelector('#trips-filter-to');
  const listEl = modal.querySelector('#trips-journal-list');
  const summaryEl = modal.querySelector('#trips-journal-summary');
  const btnRefresh = modal.querySelector('#btn-trips-refresh');
  const btnClose = modal.querySelector('#btn-close-trips-modal');

  function closeModal() {
    setModalOpen(modal, false);
  }

  async function loadTrips() {
    if (!isAuthenticated()) {
      summaryEl.textContent = 'Wymagane logowanie.';
      listEl.innerHTML = '';
      return;
    }
    summaryEl.textContent = 'Wykrywanie przejazdów...';
    listEl.innerHTML = '';

    const params = new URLSearchParams({ limit: '60' });
    const pid = getActiveProfileId();
    if (pid) params.set('profile_id', pid);
    if (fromInput?.value) params.set('from', fromInput.value);
    if (toInput?.value) params.set('to', toInput.value);

    try {
      const data = await apiJson(`/api/trips?${params.toString()}`, { method: 'GET' });
      const trips = Array.isArray(data?.trips) ? data.trips : [];
      const totalKm = trips.reduce((acc, tr) => acc + (Number(tr.distance_km) || 0), 0);
      summaryEl.textContent = `Wykryto: ${data?.total ?? trips.length} przejazdów (${totalKm.toFixed(1)} km na liście)`;

      if (!trips.length) {
        const empty = document.createElement('div');
        empty.className = 'saved-empty-hint';
        empty.textContent = 'Brak przejazdów w wybranym zakresie.';
        listEl.appendChild(empty);
        return;
      }

      trips.forEach((tr) => {
        const card = document.createElement('div');
        card.className = 'trip-card';
        const startDt = new Date(tr.start_time);
        const endDt = new Date(tr.end_time);
        const dateStr = Number.isNaN(startDt.getTime()) ? tr.start_time : startDt.toLocaleDateString('pl-PL');
        const startClock = Number.isNaN(startDt.getTime()) ? '' : startDt.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
        const endClock = Number.isNaN(endDt.getTime()) ? '' : endDt.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
        const distKm = Number(tr.distance_km || 0).toFixed(2);
        const avg = Number(tr.avg_speed_kmh || 0).toFixed(1);
        const maxSpd = Number(tr.max_speed_kmh || 0).toFixed(1);

        card.innerHTML = `
          <div class="trip-card-top">
            <div>
              <div class="trip-card-date">${escapeHtml(dateStr)} · ${escapeHtml(startClock)} – ${escapeHtml(endClock)}</div>
              <div class="trip-card-sub">${escapeHtml(tr.profile_name || 'Profil')} · ${tr.epochs_count || 0} epok</div>
            </div>
            <div class="trip-card-distance">${distKm} km</div>
          </div>
          <div class="trip-card-metrics">
            <span>Czas: <strong>${escapeHtml(formatTripDuration(tr.duration_s))}</strong></span>
            <span>Śr.: <strong>${avg} km/h</strong></span>
            <span>Maks.: <strong>${maxSpd} km/h</strong></span>
          </div>
          <div class="trip-card-actions">
            <button type="button" class="discovery-btn btn-trip-zoom">Pokaż na mapie</button>
            <button type="button" class="discovery-btn btn-trip-replay">Replay trasy</button>
            <button type="button" class="discovery-btn btn-trip-delete">Usuń</button>
          </div>
        `;

        card.querySelector('.btn-trip-zoom')?.addEventListener('click', () => {
          const bbox = tr.bbox;
          if (map && Array.isArray(bbox) && bbox.length === 4) {
            closeModal();
            try {
              map.fitBounds([[bbox[0], bbox[1]], [bbox[2], bbox[3]]], { padding: 70, maxZoom: 15, duration: 700 });
            } catch {}
          }
        });

        card.querySelector('.btn-trip-replay')?.addEventListener('click', () => {
          const day = extractTripDayUTC(tr.start_time);
          closeModal();
          events.emit(EVENTS.PLAYBACK_OPEN, {
            day,
            startTime: tr.start_time,
            endTime: tr.end_time
          });
        });

        card.querySelector('.btn-trip-delete')?.addEventListener('click', async () => {
          try {
            await apiJson('/api/trips', {
              method: 'DELETE',
              json: {
                profile_id: tr.profile_id,
                start_time: tr.start_time,
                end_time: tr.end_time
              }
            });
            showToast('Usunięto przejazd z bazy.');
            events.emit(EVENTS.EPOCHS_DELETED);
            events.emit(EVENTS.TRACKS_UPDATED);
            await loadTrips();
          } catch (err) {
            showToast(err?.message || 'Nie udało się usunąć przejazdu.');
          }
        });

        listEl.appendChild(card);
      });
    } catch (err) {
      summaryEl.textContent = err?.message || 'Błąd ładowania dziennika podróży.';
    }
  }

  function openModal() {
    setModalOpen(modal, true);
    loadTrips();
  }

  btnClose?.addEventListener('click', closeModal);
  btnRefresh?.addEventListener('click', loadTrips);
  fromInput?.addEventListener('change', loadTrips);
  toInput?.addEventListener('change', loadTrips);
  modal.addEventListener('click', (e) => { if (e.target === modal) closeModal(); });
  events.on(EVENTS.TRIPS_OPEN, openModal);

  return { open: openModal, close: closeModal, reload: loadTrips };
}
