import { useState } from 'react';
import { renderInto } from '../../core/react-root.jsx';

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

function ListRow({ title, badge, meta, children }) {
  return (
    <div className="settings-session-row">
      <div className="settings-session-info">
        <div className="settings-session-title">
          {title}
          {badge && <span className="settings-session-current">{badge}</span>}
        </div>
        <div className="settings-session-meta">{meta}</div>
      </div>
      {children}
    </div>
  );
}

const formatDateTime = (value) => (value ? new Date(value).toLocaleString('pl-PL') : '--');

function RevokeButton({ session, onRevoke }) {
  const [busy, setBusy] = useState(false);
  const revoke = async () => {
    setBusy(true);
    try {
      await onRevoke(session);
    } catch (err) {
      setBusy(false);
      window.alert(`Nie udało się unieważnić sesji: ${err.message}`);
    }
  };
  return (
    <button type="button" className="settings-session-revoke-btn" disabled={busy} onClick={revoke}>
      {busy ? '...' : 'Wyloguj'}
    </button>
  );
}

const Empty = ({ children }) => <div className="settings-sessions-empty">{children}</div>;

export function renderSessions(container, { sessions = [], message = '', error = '', onRevoke } = {}) {
  renderInto(container, error || (message ? <Empty>{message}</Empty> : sessions.map((sess) => (
    <ListRow
      key={sess.session_id}
      title={sess.device_name || `Urządzenie (${sess.platform || 'web'})`}
      badge={sess.current ? 'Bieżąca' : ''}
      meta={`Platforma: ${sess.platform || 'web'} | Ostatnio: ${formatDateTime(sess.last_seen_at)}`}
    >
      {!sess.current && <RevokeButton session={sess} onRevoke={onRevoke} />}
    </ListRow>
  ))));
}

export function renderSecurityLog(container, { events = [], message = '', error = '' } = {}) {
  renderInto(container, error || (message ? <Empty>{message}</Empty> : events.map((ev, idx) => (
    <ListRow
      key={ev.event_id || idx}
      title={formatSecurityEventType(ev.event_type)}
      meta={`${formatDateTime(ev.created_at)}${ev.ip_address ? ` · IP: ${ev.ip_address}` : ''}`}
    />
  ))));
}
