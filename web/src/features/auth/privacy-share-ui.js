import { parseMapHash } from '../../core/geo.js';
import { localDateString } from '../../core/local-date.js';
import { apiJson } from '../../core/api.js';
import { getActiveProfileId, isAuthenticated } from './session.js';

function formatShareExpiry(iso) {
  if (!iso) return 'bez limitu';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return 'nieznane';
  return dt.toLocaleString('pl-PL');
}

function buildPublicShareUrl(token) {
  if (typeof window === 'undefined' || !window.location) {
    return `?share=${encodeURIComponent(token)}`;
  }
  const base = `${window.location.origin}${window.location.pathname}`;
  return `${base}?share=${encodeURIComponent(token)}`;
}

export function buildShareParams(scope, date) {
  if (scope === 'day') return { day: date };
  if (scope === 'trip') {
    return {
      start_time: new Date(`${date}T00:00:00`).toISOString(),
      end_time: new Date(`${date}T23:59:59.999`).toISOString()
    };
  }
  return {};
}

export function buildPrivacyAndShareSectionsHtml() {
  return `
    <div class="settings-card-section" id="settings-privacy-zones-section">
      <h4 class="settings-section-title">Strefy prywatności</h4>
      <p class="settings-help-text">Strefy ukrywają np. okolicę domu lub pracy wyłącznie w publicznych linkach udostępnianych innym i rozcinają ślad wokół strefy. Nie usuwają ani nie zmieniają żadnych punktów na Twoim własnym koncie ani mapie.</p>
      <div class="settings-inline-form">
        <input type="text" id="privacy-zone-label" placeholder="Etykieta (np. Dom)" maxlength="60">
        <input type="number" id="privacy-zone-radius" placeholder="Promień m" min="100" max="5000" value="500" step="50">
      </div>
      <div class="settings-inline-form">
        <input type="number" id="privacy-zone-lat" placeholder="Szerokość (lat)" step="0.00001">
        <input type="number" id="privacy-zone-lon" placeholder="Długość (lon)" step="0.00001">
        <button type="button" class="settings-mini-btn" id="btn-privacy-zone-geo" title="Pobierz współrzędne GPS">GPS</button>
        <button type="button" class="settings-mini-btn" id="btn-privacy-zone-pick-map" title="Pobierz współrzędne z mapy">Wskaż na mapie</button>
      </div>
      <div class="settings-actions-row">
        <button type="button" class="settings-btn-primary" id="btn-add-privacy-zone">Dodaj strefę</button>
      </div>
      <div id="privacy-zones-feedback" class="settings-feedback"></div>
      <div id="settings-privacy-zones-list" class="settings-sessions-list"></div>
    </div>

    <div class="settings-card-section" id="settings-share-links-section">
      <h4 class="settings-section-title">Udostępnianie tylko do odczytu</h4>
      <div class="settings-inline-form">
        <input type="text" id="share-link-label" placeholder="Nazwa linku (np. Trasa weekendowa)" maxlength="80">
        <select id="share-link-scope" aria-label="Zakres udostępniania">
          <option value="discovery">Podsumowanie odkrycia</option>
          <option value="day">Wybrany dzień</option>
          <option value="trip">Przejazd / dzień</option>
        </select>
      </div>
      <div class="settings-inline-form">
        <input type="date" id="share-link-date" style="display:none;" aria-label="Data śladu">
        <select id="share-link-ttl" aria-label="Czas wygaśnięcia linku">
          <option value="24">Ważny 24 godz.</option>
          <option value="72">Ważny 3 dni</option>
          <option value="168" selected>Ważny 7 dni</option>
          <option value="720">Ważny 30 dni</option>
        </select>
        <button type="button" class="settings-btn-primary" id="btn-create-share-link">Utwórz link</button>
      </div>
      <div id="share-created-box" class="settings-share-created" style="display:none;"></div>
      <div id="share-links-feedback" class="settings-feedback"></div>
      <div id="settings-shares-list" class="settings-sessions-list"></div>
    </div>
  `;
}

export function initPrivacyShareSettings(modal) {
  if (!modal) return { refresh: async () => {} };

  const body = modal.querySelector('.settings-modal-body');
  const dangerSection = modal.querySelector('.settings-danger-section');
  if (body && !modal.querySelector('#settings-privacy-zones-section')) {
    const wrapper = document.createElement('div');
    wrapper.innerHTML = buildPrivacyAndShareSectionsHtml();
    const nodes = Array.from(wrapper.children);
    nodes.forEach((node) => {
      if (dangerSection) body.insertBefore(node, dangerSection);
      else body.appendChild(node);
    });
  }

  const zonesListEl = modal.querySelector('#settings-privacy-zones-list');
  const zonesFeedbackEl = modal.querySelector('#privacy-zones-feedback');
  const sharesListEl = modal.querySelector('#settings-shares-list');
  const sharesFeedbackEl = modal.querySelector('#share-links-feedback');
  const createdBoxEl = modal.querySelector('#share-created-box');
  const scopeSelect = modal.querySelector('#share-link-scope');
  const dateInput = modal.querySelector('#share-link-date');

  const syncDateVisibility = () => {
    if (!scopeSelect || !dateInput) return;
    const needsDate = scopeSelect.value === 'day' || scopeSelect.value === 'trip';
    dateInput.style.display = needsDate ? '' : 'none';
    if (needsDate && !dateInput.value) {
      dateInput.value = localDateString();
    }
  };
  scopeSelect?.addEventListener('change', syncDateVisibility);
  syncDateVisibility();

  const loadZones = async () => {
    if (!zonesListEl) return;
    if (!isAuthenticated()) {
      zonesListEl.innerHTML = '<div class="settings-sessions-empty">Zaloguj się, aby zarządzać strefami.</div>';
      return;
    }
    try {
      const data = await apiJson('/api/auth/privacy-zones');
      const zones = Array.isArray(data.zones) ? data.zones : [];
      zonesListEl.innerHTML = '';
      if (!zones.length) {
        zonesListEl.innerHTML = '<div class="settings-sessions-empty">Brak zdefiniowanych stref prywatności.</div>';
        return;
      }
      zones.forEach((z) => {
        const row = document.createElement('div');
        row.className = 'settings-session-row';
        const info = document.createElement('div');
        info.className = 'settings-session-info';
        const title = document.createElement('div');
        title.className = 'settings-session-title';
        title.textContent = z.label || 'Strefa prywatności';
        const meta = document.createElement('div');
        meta.className = 'settings-session-meta';
        meta.textContent = `${Number(z.lat).toFixed(5)}, ${Number(z.lon).toFixed(5)} · R=${Math.round(z.radius_m)} m`;
        info.append(title, meta);

        const delBtn = document.createElement('button');
        delBtn.type = 'button';
        delBtn.className = 'settings-session-revoke-btn';
        delBtn.textContent = 'Usuń';
        delBtn.addEventListener('click', async () => {
          delBtn.disabled = true;
          try {
            await apiJson(`/api/auth/privacy-zones/${encodeURIComponent(z.zone_id)}`, { method: 'DELETE' });
            await loadZones();
          } catch (err) {
            delBtn.disabled = false;
            if (zonesFeedbackEl) {
              zonesFeedbackEl.textContent = err.message || 'Nie udało się usunąć strefy.';
              zonesFeedbackEl.className = 'settings-feedback is-error';
            }
          }
        });
        row.append(info, delBtn);
        zonesListEl.appendChild(row);
      });
    } catch (err) {
      zonesListEl.textContent = `Błąd stref prywatności: ${err.message || 'nieznany'}`;
    }
  };

  const loadShares = async () => {
    if (!sharesListEl) return;
    if (!isAuthenticated()) {
      sharesListEl.innerHTML = '<div class="settings-sessions-empty">Zaloguj się, aby tworzyć linki.</div>';
      return;
    }
    try {
      const data = await apiJson('/api/share');
      const shares = Array.isArray(data.shares) ? data.shares : [];
      sharesListEl.innerHTML = '';
      if (!shares.length) {
        sharesListEl.innerHTML = '<div class="settings-sessions-empty">Brak utworzonych linków.</div>';
        return;
      }
      shares.forEach((sh) => {
        const row = document.createElement('div');
        row.className = 'settings-session-row';
        const info = document.createElement('div');
        info.className = 'settings-session-info';
        const title = document.createElement('div');
        title.className = 'settings-session-title';
        title.textContent = sh.label || `Udostępnienie (${sh.scope})`;
        const meta = document.createElement('div');
        meta.className = 'settings-session-meta';
        const statusLabel = sh.revoked_at ? 'Unieważniony' : `Wygasa: ${formatShareExpiry(sh.expires_at)}`;
        meta.textContent = `${sh.scope} · ${statusLabel}`;
        info.append(title, meta);
        row.appendChild(info);

        if (!sh.revoked_at) {
          const revBtn = document.createElement('button');
          revBtn.type = 'button';
          revBtn.className = 'settings-session-revoke-btn';
          revBtn.textContent = 'Unieważnij';
          revBtn.addEventListener('click', async () => {
            revBtn.disabled = true;
            try {
              await apiJson(`/api/share/${encodeURIComponent(sh.share_id)}`, { method: 'DELETE' });
              await loadShares();
            } catch (err) {
              revBtn.disabled = false;
              if (sharesFeedbackEl) {
                sharesFeedbackEl.textContent = err.message || 'Nie udało się unieważnić linku.';
                sharesFeedbackEl.className = 'settings-feedback is-error';
              }
            }
          });
          row.appendChild(revBtn);
        }
        sharesListEl.appendChild(row);
      });
    } catch (err) {
      sharesListEl.textContent = `Błąd linków: ${err.message || 'nieznany'}`;
    }
  };

  modal.querySelector('#btn-privacy-zone-geo')?.addEventListener('click', () => {
    if (!navigator.geolocation) {
      if (zonesFeedbackEl) {
        zonesFeedbackEl.textContent = 'Geolokalizacja niedostępna w tej przeglądarce.';
        zonesFeedbackEl.className = 'settings-feedback is-error';
      }
      return;
    }
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        const latEl = modal.querySelector('#privacy-zone-lat');
        const lonEl = modal.querySelector('#privacy-zone-lon');
        if (latEl) latEl.value = pos.coords.latitude.toFixed(5);
        if (lonEl) lonEl.value = pos.coords.longitude.toFixed(5);
      },
      (err) => {
        if (zonesFeedbackEl) {
          zonesFeedbackEl.textContent = `GPS: ${err.message || 'brak uprawnień'}`;
          zonesFeedbackEl.className = 'settings-feedback is-error';
        }
      },
      { enableHighAccuracy: false, timeout: 5000 }
    );
  });

  modal.querySelector('#btn-privacy-zone-pick-map')?.addEventListener('click', () => {
    const latEl = modal.querySelector('#privacy-zone-lat');
    const lonEl = modal.querySelector('#privacy-zone-lon');
    const mapInstance = typeof window !== 'undefined' ? window.__nnaperMap : null;

    if (mapInstance && typeof mapInstance.once === 'function') {
      modal.style.display = 'none';
      const canvas = mapInstance.getCanvas?.();
      const prevCursor = canvas ? canvas.style.cursor : '';
      if (canvas) canvas.style.cursor = 'crosshair';
      mapInstance.once('click', (e) => {
        if (canvas) canvas.style.cursor = prevCursor;
        if (latEl && e?.lngLat) latEl.value = e.lngLat.lat.toFixed(5);
        if (lonEl && e?.lngLat) lonEl.value = e.lngLat.lng.toFixed(5);
        modal.style.display = 'flex';
        if (zonesFeedbackEl) {
          zonesFeedbackEl.textContent = 'Pobrano współrzędne z klikniętego punktu na mapie.';
          zonesFeedbackEl.className = 'settings-feedback is-success';
        }
      });
      return;
    }

    const parsed = typeof window !== 'undefined' ? parseMapHash(window.location.hash) : null;
    if (parsed && Number.isFinite(parsed.lat) && Number.isFinite(parsed.lng)) {
      if (latEl) latEl.value = parsed.lat.toFixed(5);
      if (lonEl) lonEl.value = parsed.lng.toFixed(5);
      if (zonesFeedbackEl) {
        zonesFeedbackEl.textContent = 'Pobrano współrzędne ze środka widoku mapy.';
        zonesFeedbackEl.className = 'settings-feedback is-success';
      }
    } else if (zonesFeedbackEl) {
      zonesFeedbackEl.textContent = 'Przesuń mapę lub użyj przycisku GPS, aby pobrać współrzędne.';
      zonesFeedbackEl.className = 'settings-feedback is-error';
    }
  });

  modal.querySelector('#btn-add-privacy-zone')?.addEventListener('click', async () => {
    const label = modal.querySelector('#privacy-zone-label')?.value.trim() || 'Strefa prywatności';
    const lat = Number(modal.querySelector('#privacy-zone-lat')?.value);
    const lon = Number(modal.querySelector('#privacy-zone-lon')?.value);
    const radius_m = Number(modal.querySelector('#privacy-zone-radius')?.value || 500);
    if (!Number.isFinite(lat) || !Number.isFinite(lon)) {
      if (zonesFeedbackEl) {
        zonesFeedbackEl.textContent = 'Podaj poprawne współrzędne lat i lon.';
        zonesFeedbackEl.className = 'settings-feedback is-error';
      }
      return;
    }
    try {
      await apiJson('/api/auth/privacy-zones', {
        method: 'POST',
        json: { label, lat, lon, radius_m }
      });
      if (zonesFeedbackEl) {
        zonesFeedbackEl.textContent = 'Dodano strefę prywatności.';
        zonesFeedbackEl.className = 'settings-feedback is-success';
      }
      await loadZones();
    } catch (err) {
      if (zonesFeedbackEl) {
        zonesFeedbackEl.textContent = err.message || 'Błąd dodawania strefy.';
        zonesFeedbackEl.className = 'settings-feedback is-error';
      }
    }
  });

  modal.querySelector('#btn-create-share-link')?.addEventListener('click', async () => {
    const scope = scopeSelect?.value || 'discovery';
    const label = modal.querySelector('#share-link-label')?.value.trim() || '';
    const ttl_hours = Number(modal.querySelector('#share-link-ttl')?.value || 168);
    const dateVal = dateInput?.value || localDateString();
    const params = buildShareParams(scope, dateVal);

    try {
      const res = await apiJson('/api/share', {
        method: 'POST',
        json: {
          profile_id: getActiveProfileId() || 'all',
          scope,
          label,
          params,
          ttl_hours
        }
      });
      const publicUrl = buildPublicShareUrl(res.token || '');
      if (createdBoxEl) {
        createdBoxEl.style.display = 'flex';
        createdBoxEl.innerHTML = '';
        const input = document.createElement('input');
        input.type = 'text';
        input.readOnly = true;
        input.value = publicUrl;
        const copyBtn = document.createElement('button');
        copyBtn.type = 'button';
        copyBtn.className = 'settings-mini-btn';
        copyBtn.textContent = 'Kopiuj';
        copyBtn.addEventListener('click', async () => {
          await navigator.clipboard?.writeText?.(publicUrl).catch(() => {});
          copyBtn.textContent = 'Skopiowano';
        });
        createdBoxEl.append(input, copyBtn);
      }
      if (sharesFeedbackEl) {
        sharesFeedbackEl.textContent = 'Utworzono link do odczytu.';
        sharesFeedbackEl.className = 'settings-feedback is-success';
      }
      await loadShares();
    } catch (err) {
      if (sharesFeedbackEl) {
        sharesFeedbackEl.textContent = err.message || 'Błąd tworzenia linku.';
        sharesFeedbackEl.className = 'settings-feedback is-error';
      }
    }
  });

  const refresh = async () => {
    await Promise.all([loadZones(), loadShares()]);
  };

  return { refresh };
}
