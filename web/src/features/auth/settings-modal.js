import { setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import {
  deleteUserAccount,
  getCurrentUser,
  isAuthenticated,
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

          <div class="settings-card-section settings-danger-section">
            <div class="settings-section-heading settings-danger-heading">Strefa niebezpieczna</div>
            <p class="settings-danger-desc">
              Usunięcie konta bezpowrotnie kasuje Twoje dane logowania, wszystkie profile oraz zapisane trasy GPS.
            </p>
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

  const close = () => setModalOpen(modal, false);

  const open = () => {
    const user = getCurrentUser();
    const uInput = modal.querySelector('#settings-username');
    const eInput = modal.querySelector('#settings-email');
    const curPass = modal.querySelector('#settings-current-password');
    const newPass = modal.querySelector('#settings-new-password');
    const feedback = modal.querySelector('#settings-save-feedback');

    if (uInput) uInput.value = user?.username || '';
    if (eInput) eInput.value = user?.email || '';
    if (curPass) curPass.value = '';
    if (newPass) newPass.value = '';
    if (feedback) feedback.textContent = '';

    setModalOpen(modal, true, uInput);
  };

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

  modal.querySelector('#btn-delete-account')?.addEventListener('click', async () => {
    if (!isAuthenticated()) {
      window.alert('Musisz być zalogowany, aby usunąć konto.');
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
      await deleteUserAccount();
      close();
      window.alert('Twoje konto oraz wszystkie dane zostały bezpowrotnie usunięte.');
    } catch (err) {
      window.alert(`Błąd usuwania konta: ${err.message}`);
    } finally {
      if (btn) {
        btn.disabled = false;
        btn.textContent = 'Usuń konto';
      }
    }
  });

  events.on(EVENTS.SETTINGS_OPEN, open);
  return { open, close };
}
