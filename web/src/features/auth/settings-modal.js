import { apiFetch } from '../../core/api.js';
import { setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import {
  getServerUrlOverride,
  isNativePlatform,
  setServerUrlOverride
} from '../../mobile/native-bridge.js';
import { initPrivacyShareSettings } from './privacy-share-ui.js';
import { initSecuritySettings } from './security-settings-ui.js';
import {
  deleteUserAccount,
  fetchActiveSessions,
  getCurrentUser,
  isAuthenticated,
  revokeSession,
  updateAccountSettings
} from './session.js';

const MIN_PASSWORD_LEN = 8;

export function initSettingsModal() {
  let modal = document.getElementById('nnaper-settings-modal');
  if (!modal) {
    modal = document.createElement('div');
    modal.id = 'nnaper-settings-modal';
    modal.className = 'export-modal-backdrop';
    modal.style.display = 'none';
    modal.setAttribute('aria-hidden', 'true');
    modal.innerHTML = `
      <div class="export-modal settings-modal-card" role="dialog" aria-modal="true" aria-labelledby="settings-modal-title">
        <div class="settings-modal-header">
          <div>
            <h3 id="settings-modal-title" class="settings-modal-title">Ustawienia</h3>
            <p class="settings-modal-subtitle">Konto użytkownika i dane logowania</p>
          </div>
          <button type="button" id="btn-close-settings-modal" class="export-close-btn" aria-label="Zamknij">&times;</button>
        </div>
        <div class="settings-modal-body">
          <div class="settings-card-section">
            <div class="settings-section-heading">Konto użytkownika</div>
            <div class="settings-form-grid">
              <label class="settings-field-label">
                <span>Nazwa użytkownika</span>
                <input type="text" id="settings-username" class="settings-dark-input" placeholder="Twój nick..." autocomplete="username" />
              </label>
              <label class="settings-field-label">
                <span>Adres e-mail</span>
                <input type="email" id="settings-email" class="settings-dark-input" placeholder="email@domena.pl" autocomplete="email" />
              </label>
              <label class="settings-field-label">
                <span>Obecne hasło</span>
                <input type="password" id="settings-current-password" class="settings-dark-input" placeholder="••••••••" autocomplete="current-password" />
              </label>
              <label class="settings-field-label">
                <span>Nowe hasło</span>
                <input type="password" id="settings-new-password" class="settings-dark-input" placeholder="Min. ${MIN_PASSWORD_LEN} znaków..." autocomplete="new-password" />
              </label>
            </div>
            <div class="settings-actions-row">
              <span id="settings-save-feedback" class="settings-save-feedback"></span>
              <button type="button" id="btn-save-account-settings" class="export-btn-primary settings-save-btn">Zapisz konto</button>
            </div>
          </div>

          <div class="settings-card-section">
            <div class="settings-section-heading">Prywatność i dane (RODO)</div>
            <p class="settings-privacy-desc">
              Możesz pobrać kopię danych swojego konta (Art. 20 RODO) oraz zapoznać się z zasadami przetwarzania danych i źródłami OSM.
            </p>
            <div class="settings-privacy-actions">
              <button type="button" id="btn-export-account-data" class="export-btn-primary settings-save-btn">Pobierz kopię danych (JSON)</button>
              <a href="legal/privacy.html" target="_blank" rel="noopener noreferrer" class="settings-legal-link">Polityka Prywatności</a>
              <a href="legal/attributions.html" target="_blank" rel="noopener noreferrer" class="settings-legal-link">Źródła OSM</a>
            </div>
          </div>

          <div class="settings-card-section" id="settings-sessions-section">
            <div class="settings-sessions-header">
              <div class="settings-section-heading">Aktywne sesje urządzeń</div>
              <button type="button" id="btn-refresh-sessions" class="settings-btn-inline">Odśwież</button>
            </div>
            <div id="settings-sessions-list" class="settings-sessions-list"></div>
          </div>

          <div class="settings-card-section" id="settings-native-server-section" style="display: none;">
            <div class="settings-section-heading">Serwer NNAPER (Aplikacja mobilna)</div>
            <div class="auth-native-server-row">
              <input type="url" id="settings-native-server-url" class="settings-dark-input" placeholder="https://nnaper.example.com" autocomplete="url" />
              <button type="button" id="btn-settings-save-server" class="export-btn-primary settings-save-btn">Zapisz URL</button>
            </div>
            <div id="settings-native-server-feedback" class="auth-native-server-feedback"></div>
          </div>

          <div class="settings-card-section settings-danger-section">
            <div class="settings-section-heading settings-danger-heading">Strefa niebezpieczna</div>
            <p class="settings-danger-desc">
              Usunięcie konta bezpowrotnie kasuje Twoje dane logowania, wszystkie profile oraz zapisane trasy GPS.
            </p>
            <div class="settings-inline-form">
              <input type="password" id="delete-account-password" placeholder="Aktualne hasło" autocomplete="current-password" aria-label="Aktualne hasło">
              <input type="text" id="delete-account-code" placeholder="Kod 2FA (jeśli włączone)" autocomplete="one-time-code" aria-label="Kod 2FA lub kod zapasowy">
            </div>
            <div class="settings-danger-actions">
              <button type="button" id="btn-delete-account" class="export-btn-danger settings-delete-btn">
                Usuń konto
              </button>
            </div>
          </div>
        </div>
      </div>
    `;
    document.body.appendChild(modal);
  }

  const loadSessions = async () => {
    const listEl = modal.querySelector('#settings-sessions-list');
    if (!listEl) return;
    if (!isAuthenticated()) {
      listEl.innerHTML = '<div class="settings-sessions-empty">Zaloguj się, aby zobaczyć sesje.</div>';
      return;
    }
    listEl.innerHTML = '<div class="settings-sessions-empty">Ładowanie sesji...</div>';
    try {
      const sessions = await fetchActiveSessions();
      listEl.innerHTML = '';
      if (!sessions.length) {
        listEl.innerHTML = '<div class="settings-sessions-empty">Brak aktywnych sesji.</div>';
        return;
      }
      sessions.forEach((sess) => {
        const row = document.createElement('div');
        row.className = 'settings-session-row';
        const info = document.createElement('div');
        info.className = 'settings-session-info';

        const title = document.createElement('div');
        title.className = 'settings-session-title';
        title.textContent = sess.device_name || `Urządzenie (${sess.platform || 'web'})`;
        if (sess.current) {
          const badge = document.createElement('span');
          badge.className = 'settings-session-current';
          badge.textContent = 'Bieżąca';
          title.appendChild(badge);
        }

        const meta = document.createElement('div');
        meta.className = 'settings-session-meta';
        const seen = sess.last_seen_at ? new Date(sess.last_seen_at).toLocaleString('pl-PL') : '--';
        meta.textContent = `Platforma: ${sess.platform || 'web'} | Ostatnio: ${seen}`;

        info.appendChild(title);
        info.appendChild(meta);
        row.appendChild(info);

        if (!sess.current) {
          const revokeBtn = document.createElement('button');
          revokeBtn.type = 'button';
          revokeBtn.className = 'settings-session-revoke-btn';
          revokeBtn.textContent = 'Wyloguj';
          revokeBtn.addEventListener('click', async () => {
            revokeBtn.disabled = true;
            revokeBtn.textContent = '...';
            try {
              await revokeSession(sess.session_id);
              await loadSessions();
            } catch (err) {
              revokeBtn.disabled = false;
              revokeBtn.textContent = 'Wyloguj';
              window.alert(`Nie udało się unieważnić sesji: ${err.message}`);
            }
          });
          row.appendChild(revokeBtn);
        }
        listEl.appendChild(row);
      });
    } catch (err) {
      listEl.textContent = `Błąd ładowania sesji: ${err.message || 'nieznany błąd'}`;
    }
  };

  const privacyShare = initPrivacyShareSettings(modal);
  const securityUI = initSecuritySettings(modal, { onSessionsChanged: loadSessions });

  const close = () => setModalOpen(modal, false);

  const open = () => {
    const user = getCurrentUser();
    const uInput = modal.querySelector('#settings-username');
    const eInput = modal.querySelector('#settings-email');
    const curPass = modal.querySelector('#settings-current-password');
    const newPass = modal.querySelector('#settings-new-password');
    const feedback = modal.querySelector('#settings-save-feedback');
    const nativeSec = modal.querySelector('#settings-native-server-section');
    const nativeInput = modal.querySelector('#settings-native-server-url');
    const nativeFeedback = modal.querySelector('#settings-native-server-feedback');

    if (uInput) uInput.value = user?.username || '';
    if (eInput) eInput.value = user?.email || '';
    if (curPass) curPass.value = '';
    if (newPass) newPass.value = '';
    if (feedback) feedback.textContent = '';
    if (nativeSec) {
      nativeSec.style.display = isNativePlatform() ? 'block' : 'none';
    }
    if (nativeInput) nativeInput.value = getServerUrlOverride();
    if (nativeFeedback) nativeFeedback.textContent = '';

    setModalOpen(modal, true, uInput);
    loadSessions();
    privacyShare.refresh();
    securityUI.refresh();
  };

  modal.querySelector('#btn-refresh-sessions')?.addEventListener('click', loadSessions);
  modal.querySelector('#btn-settings-save-server')?.addEventListener('click', async () => {
    const nativeInput = modal.querySelector('#settings-native-server-url');
    const nativeFeedback = modal.querySelector('#settings-native-server-feedback');
    try {
      const saved = await setServerUrlOverride(nativeInput?.value || '');
      if (nativeFeedback) {
        nativeFeedback.textContent = saved ? `Zapisano: ${saved}` : 'Wyczyszczono adres serwera.';
        nativeFeedback.classList.remove('is-error');
      }
    } catch (err) {
      if (nativeFeedback) {
        nativeFeedback.textContent = err.message || 'Nieprawidłowy adres URL.';
        nativeFeedback.classList.add('is-error');
      }
    }
  });

  modal.querySelector('#btn-close-settings-modal')?.addEventListener('click', close);
  modal.addEventListener('click', (e) => {
    if (e.target === modal) close();
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && modal.style.display !== 'none') close();
  });

  modal.querySelector('#btn-save-account-settings')?.addEventListener('click', async () => {
    const feedback = modal.querySelector('#settings-save-feedback');
    if (!isAuthenticated()) {
      if (feedback) feedback.textContent = 'Zaloguj się, aby zmienić dane konta.';
      return;
    }

    const username = (modal.querySelector('#settings-username')?.value || '').trim();
    const email = (modal.querySelector('#settings-email')?.value || '').trim();
    const currentPassword = modal.querySelector('#settings-current-password')?.value || '';
    const newPassword = modal.querySelector('#settings-new-password')?.value || '';

    if (newPassword && newPassword.length < MIN_PASSWORD_LEN) {
      if (feedback) feedback.textContent = `Błąd: Nowe hasło musi mieć co najmniej ${MIN_PASSWORD_LEN} znaków.`;
      return;
    }

    if (feedback) feedback.textContent = 'Zapisywanie...';
    try {
      await updateAccountSettings({
        username,
        email,
        current_password: currentPassword,
        new_password: newPassword
      });
      const curPass = modal.querySelector('#settings-current-password');
      const newPass = modal.querySelector('#settings-new-password');
      if (curPass) curPass.value = '';
      if (newPass) newPass.value = '';
      if (feedback) feedback.textContent = 'Zapisano zmiany konta!';
    } catch (err) {
      if (feedback) feedback.textContent = `Błąd: ${err.message || 'Nie udało się zapisać ustawień'}`;
    }
  });

  modal.querySelector('#btn-export-account-data')?.addEventListener('click', async () => {
    if (!isAuthenticated()) {
      window.alert('Musisz być zalogowany, aby pobrać kopię danych.');
      return;
    }
    const btn = modal.querySelector('#btn-export-account-data');
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'Przygotowywanie...';
    }
    try {
      const res = await apiFetch('/api/auth/account/export', { method: 'GET', cache: 'no-store' });
      if (!res.ok) {
        throw new Error(`HTTP ${res.status}`);
      }
      const blob = await res.blob();
      const disp = res.headers.get('Content-Disposition') || '';
      const fnMatch = disp.match(/filename="([^"]+)"/i);
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = fnMatch ? fnMatch[1] : 'nnaper_account_data.json';
      document.body.appendChild(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch (err) {
      window.alert(`Nie udało się pobrać kopii danych: ${err.message}`);
    } finally {
      if (btn) {
        btn.disabled = false;
        btn.textContent = 'Pobierz kopię danych (JSON)';
      }
    }
  });

  modal.querySelector('#btn-delete-account')?.addEventListener('click', async () => {
    if (!isAuthenticated()) {
      window.alert('Musisz być zalogowany, aby usunąć konto.');
      return;
    }
    const passwordEl = modal.querySelector('#delete-account-password');
    const codeEl = modal.querySelector('#delete-account-code');
    if (!passwordEl?.value) {
      window.alert('Podaj aktualne hasło, aby usunąć konto.');
      passwordEl?.focus();
      return;
    }
    if (!window.confirm('Czy na pewno chcesz BEZPOWROTNIE usunąć swoje konto oraz WSZYSTKIE profile i trasy GPS?\n\nTej operacji NIE MOŻNA cofnąć!')) {
      return;
    }
    const btn = modal.querySelector('#btn-delete-account');
    if (btn) {
      btn.disabled = true;
      btn.textContent = 'Usuwanie konta...';
    }
    try {
      await deleteUserAccount(passwordEl.value, codeEl?.value.trim() || '');
      close();
      window.alert('Twoje konto oraz wszystkie dane zostały bezpowrotnie usunięte.');
    } catch (err) {
      window.alert(`Błąd usuwania konta: ${err.message}`);
    } finally {
      passwordEl.value = '';
      if (codeEl) codeEl.value = '';
      if (btn) {
        btn.disabled = false;
        btn.textContent = 'Usuń konto';
      }
    }
  });

  events.on(EVENTS.SETTINGS_OPEN, open);
  return { open, close };
}
