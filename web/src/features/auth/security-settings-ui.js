import { apiJson } from '../../core/api.js';
import { getCurrentUser, isAuthenticated, updateCurrentUser } from './session.js';

const SECURITY_EVENT_LABELS = {
  login: 'Logowanie',
  login_failed: 'Nieudane logowanie',
  login_2fa_failed: 'Błędny kod 2FA',
  password_changed: 'Zmiana hasła',
  '2fa_enabled': 'Włączenie 2FA (TOTP)',
  '2fa_disabled': 'Wyłączenie 2FA (TOTP)',
  password_reset_by_admin: 'Reset hasła przez administratora',
  identity_check_failed: 'Nieudane potwierdzenie tożsamości',
  session_revoked: 'Unieważnienie sesji',
  account_exported: 'Eksport danych RODO'
};

export function formatSecurityEventType(type) {
  return SECURITY_EVENT_LABELS[type] || type || 'Zdarzenie';
}

export function buildSecuritySettingsHtml() {
  return `
    <div class="settings-card-section" id="settings-security-advanced-section">
      <div class="settings-section-heading">Zmiana hasła i bezpieczeństwo</div>
      <div class="settings-inline-form">
        <input type="password" id="sec-current-password" placeholder="Obecne hasło" autocomplete="current-password">
        <input type="password" id="sec-new-password" placeholder="Nowe hasło (min. 8 znaków)" autocomplete="new-password">
      </div>
      <label class="settings-checkbox-row" for="settings-revoke-other-sessions">
        <input type="checkbox" id="settings-revoke-other-sessions" checked>
        <span>Wyloguj wszystkie pozostałe aktywne sesje</span>
      </label>
      <div class="settings-actions-row">
        <button type="button" id="btn-change-password-only" class="settings-btn-primary">Zmień hasło</button>
      </div>
      <div id="sec-password-feedback" class="settings-feedback"></div>
    </div>

    <div class="settings-card-section" id="settings-2fa-section">
      <div class="settings-sessions-header">
        <div class="settings-section-heading">Uwierzytelnianie dwuskładnikowe (2FA / TOTP)</div>
        <span id="settings-2fa-status" class="settings-2fa-badge">Wyłączone</span>
      </div>
      <div id="settings-2fa-enable-flow">
        <button type="button" id="btn-2fa-setup" class="settings-btn-primary">Konfiguruj 2FA</button>
        <div id="settings-2fa-setup-box" style="display:none; margin-top:8px;">
          <p class="settings-help-text">Dodaj poniższy klucz w aplikacji uwierzytelniającej (Google Authenticator, Aegis, 1Password):</p>
          <div class="settings-share-created">
            <input type="text" id="settings-2fa-secret" readonly aria-label="Sekret TOTP">
            <button type="button" id="btn-2fa-copy-uri" class="settings-mini-btn">Kopiuj URI</button>
          </div>
          <div class="settings-inline-form">
            <input type="text" id="settings-2fa-enable-code" placeholder="6-cyfrowy kod z aplikacji" inputmode="numeric" maxlength="12">
            <button type="button" id="btn-2fa-enable" class="settings-btn-primary">Aktywuj 2FA</button>
          </div>
        </div>
        <div id="settings-2fa-backup-codes" class="settings-backup-codes" style="display:none;"></div>
      </div>
      <div id="settings-2fa-disable-box" style="display:none; margin-top:8px;">
        <div class="settings-inline-form">
          <input type="password" id="settings-2fa-disable-password" placeholder="Obecne hasło" autocomplete="current-password">
          <input type="text" id="settings-2fa-disable-code" placeholder="Kod 2FA lub zapasowy" maxlength="16">
        </div>
        <button type="button" id="btn-2fa-disable" class="settings-session-revoke-btn">Wyłącz 2FA</button>
      </div>
      <div id="settings-2fa-feedback" class="settings-feedback"></div>
    </div>

    <div class="settings-card-section" id="settings-security-log-section">
      <div class="settings-sessions-header">
        <div class="settings-section-heading">Dziennik zdarzeń bezpieczeństwa</div>
        <button type="button" id="btn-refresh-security-log" class="settings-btn-inline">Odśwież</button>
      </div>
      <div id="settings-security-log-list" class="settings-sessions-list"></div>
    </div>
  `;
}

export function initSecuritySettings(modal, { onSessionsChanged } = {}) {
  if (!modal) return { refresh: async () => {} };

  const body = modal.querySelector('.settings-modal-body');
  const sessionsSection = modal.querySelector('#settings-sessions-section');
  if (body && !modal.querySelector('#settings-security-advanced-section')) {
    const wrapper = document.createElement('div');
    wrapper.innerHTML = buildSecuritySettingsHtml();
    Array.from(wrapper.children).forEach((node) => {
      if (sessionsSection) body.insertBefore(node, sessionsSection);
      else body.appendChild(node);
    });
  }

  let latestOtpAuthUri = '';
  const pwFeedback = modal.querySelector('#sec-password-feedback');
  const twoFaFeedback = modal.querySelector('#settings-2fa-feedback');
  const statusBadge = modal.querySelector('#settings-2fa-status');
  const setupBox = modal.querySelector('#settings-2fa-setup-box');
  const enableFlow = modal.querySelector('#settings-2fa-enable-flow');
  const disableBox = modal.querySelector('#settings-2fa-disable-box');
  const backupBox = modal.querySelector('#settings-2fa-backup-codes');
  const logList = modal.querySelector('#settings-security-log-list');

  const syncTwoFactorView = () => {
    const user = getCurrentUser();
    const enabled = Boolean(user?.totp_enabled);
    if (statusBadge) {
      statusBadge.textContent = enabled ? 'Włączone' : 'Wyłączone';
      statusBadge.classList.toggle('is-enabled', enabled);
    }
    if (enableFlow) {
      const setupBtn = modal.querySelector('#btn-2fa-setup');
      if (setupBtn) setupBtn.style.display = enabled ? 'none' : '';
      if (enabled && setupBox) setupBox.style.display = 'none';
    }
    if (disableBox) {
      disableBox.style.display = enabled ? 'block' : 'none';
    }
  };

  const loadSecurityLog = async () => {
    if (!logList) return;
    if (!isAuthenticated()) {
      logList.innerHTML = '<div class="settings-sessions-empty">Zaloguj się, aby zobaczyć dziennik.</div>';
      return;
    }
    try {
      const data = await apiJson('/api/auth/security-log?limit=25');
      const items = Array.isArray(data.events) ? data.events : [];
      logList.innerHTML = '';
      if (!items.length) {
        logList.innerHTML = '<div class="settings-sessions-empty">Brak zarejestrowanych zdarzeń.</div>';
        return;
      }
      items.forEach((ev) => {
        const row = document.createElement('div');
        row.className = 'settings-session-row';
        const info = document.createElement('div');
        info.className = 'settings-session-info';
        const title = document.createElement('div');
        title.className = 'settings-session-title';
        title.textContent = formatSecurityEventType(ev.event_type);
        const meta = document.createElement('div');
        meta.className = 'settings-session-meta';
        const ts = ev.created_at ? new Date(ev.created_at).toLocaleString('pl-PL') : '--';
        meta.textContent = `${ts}${ev.ip_address ? ` · IP: ${ev.ip_address}` : ''}`;
        info.append(title, meta);
        row.appendChild(info);
        logList.appendChild(row);
      });
    } catch (err) {
      logList.textContent = `Błąd dziennika: ${err.message || 'nieznany'}`;
    }
  };

  modal.querySelector('#btn-change-password-only')?.addEventListener('click', async () => {
    const currentPassword = modal.querySelector('#sec-current-password')?.value || '';
    const newPassword = modal.querySelector('#sec-new-password')?.value || '';
    const revokeOthers = Boolean(modal.querySelector('#settings-revoke-other-sessions')?.checked);
    if (!currentPassword || newPassword.length < 8) {
      if (pwFeedback) {
        pwFeedback.textContent = 'Podaj obecne hasło i nowe hasło (min. 8 znaków).';
        pwFeedback.className = 'settings-feedback is-error';
      }
      return;
    }
    try {
      const res = await apiJson('/api/auth/password/change', {
        method: 'POST',
        json: {
          current_password: currentPassword,
          new_password: newPassword,
          revoke_other_sessions: revokeOthers
        }
      });
      const curEl = modal.querySelector('#sec-current-password');
      const newEl = modal.querySelector('#sec-new-password');
      if (curEl) curEl.value = '';
      if (newEl) newEl.value = '';
      if (pwFeedback) {
        pwFeedback.textContent = `Hasło zostało zmienione (wylogowano sesji: ${res.revoked_count || 0}).`;
        pwFeedback.className = 'settings-feedback is-success';
      }
      onSessionsChanged?.();
      await loadSecurityLog();
    } catch (err) {
      if (pwFeedback) {
        pwFeedback.textContent = err.message || 'Błąd zmiany hasła.';
        pwFeedback.className = 'settings-feedback is-error';
      }
    }
  });

  modal.querySelector('#btn-2fa-setup')?.addEventListener('click', async () => {
    try {
      const data = await apiJson('/api/auth/2fa/setup', { method: 'POST', json: {} });
      latestOtpAuthUri = data.otpauth_uri || '';
      const secretEl = modal.querySelector('#settings-2fa-secret');
      if (secretEl) secretEl.value = data.secret || '';
      if (setupBox) setupBox.style.display = 'block';
      if (backupBox) backupBox.style.display = 'none';
      if (twoFaFeedback) {
        twoFaFeedback.textContent = 'Wpisz kod z aplikacji, aby aktywować 2FA.';
        twoFaFeedback.className = 'settings-feedback';
      }
    } catch (err) {
      if (twoFaFeedback) {
        twoFaFeedback.textContent = err.message || 'Nie udało się rozpocząć konfiguracji 2FA.';
        twoFaFeedback.className = 'settings-feedback is-error';
      }
    }
  });

  modal.querySelector('#btn-2fa-copy-uri')?.addEventListener('click', async () => {
    if (!latestOtpAuthUri) return;
    await navigator.clipboard?.writeText?.(latestOtpAuthUri).catch(() => {});
    if (twoFaFeedback) {
      twoFaFeedback.textContent = 'Skopiowano URI otpauth:// do schowka.';
      twoFaFeedback.className = 'settings-feedback is-success';
    }
  });

  modal.querySelector('#btn-2fa-enable')?.addEventListener('click', async () => {
    const code = modal.querySelector('#settings-2fa-enable-code')?.value.trim() || '';
    try {
      const res = await apiJson('/api/auth/2fa/enable', {
        method: 'POST',
        json: { code }
      });
      updateCurrentUser({ totp_enabled: true });
      syncTwoFactorView();
      if (backupBox && Array.isArray(res.backup_codes)) {
        backupBox.style.display = 'block';
        backupBox.innerHTML = `<div class="settings-help-text">Jednorazowe kody zapasowe (zapisz w bezpiecznym miejscu):</div><code>${res.backup_codes.join('  ')}</code>`;
      }
      if (twoFaFeedback) {
        twoFaFeedback.textContent = 'Uwierzytelnianie 2FA zostało aktywowane.';
        twoFaFeedback.className = 'settings-feedback is-success';
      }
      await loadSecurityLog();
    } catch (err) {
      if (twoFaFeedback) {
        twoFaFeedback.textContent = err.message || 'Nieprawidłowy kod weryfikacyjny.';
        twoFaFeedback.className = 'settings-feedback is-error';
      }
    }
  });

  modal.querySelector('#btn-2fa-disable')?.addEventListener('click', async () => {
    const current_password = modal.querySelector('#settings-2fa-disable-password')?.value || '';
    const code = modal.querySelector('#settings-2fa-disable-code')?.value.trim() || '';
    try {
      await apiJson('/api/auth/2fa/disable', {
        method: 'POST',
        json: { current_password, code }
      });
      updateCurrentUser({ totp_enabled: false });
      syncTwoFactorView();
      if (backupBox) backupBox.style.display = 'none';
      if (twoFaFeedback) {
        twoFaFeedback.textContent = 'Uwierzytelnianie 2FA zostało wyłączone.';
        twoFaFeedback.className = 'settings-feedback is-success';
      }
      await loadSecurityLog();
    } catch (err) {
      if (twoFaFeedback) {
        twoFaFeedback.textContent = err.message || 'Nie udało się wyłączyć 2FA.';
        twoFaFeedback.className = 'settings-feedback is-error';
      }
    }
  });

  modal.querySelector('#btn-refresh-security-log')?.addEventListener('click', loadSecurityLog);

  const refresh = async () => {
    syncTwoFactorView();
    await loadSecurityLog();
  };

  return { refresh };
}
