import { setModalOpen } from '../../core/dom.js';
import { events, EVENTS } from '../../core/events.js';
import { renderInto } from '../../core/react-root.jsx';
import { isAuthenticated } from '../auth/session.js';

export function StatsModalFrame({ id, title, subtitle, onClose, children }) {
  return (
    <div className="export-modal trips-modal-dialog" role="dialog" aria-modal="true" aria-labelledby={`${id}-title`}>
      <div className="settings-modal-header">
        <div>
          <h3 id={`${id}-title`} className="settings-modal-title">{title}</h3>
          <p className="settings-modal-subtitle">{subtitle}</p>
        </div>
        <button type="button" className="export-close-btn" aria-label="Zamknij" onClick={onClose}>&times;</button>
      </div>
      <div className="stats-modal-body">{children}</div>
    </div>
  );
}

/** Okno, którego zawartość istnieje tylko, gdy jest otwarte, więc każde otwarcie pobiera świeże dane. */
export function initStatsModal(id, openEvent, Content) {
  const modal = document.createElement('div');
  modal.id = id;
  modal.className = 'export-modal-backdrop';
  modal.style.display = 'none';
  modal.setAttribute('aria-hidden', 'true');
  document.body.appendChild(modal);

  const isOpen = () => modal.style.display !== 'none';
  function close() {
    if (!isOpen()) return;
    setModalOpen(modal, false);
    renderInto(modal, null);
  }
  function open() {
    if (!isAuthenticated()) return;
    renderInto(modal, <Content id={id} onClose={close} />);
    setModalOpen(modal, true, modal.querySelector('.export-close-btn'));
  }

  modal.addEventListener('click', (e) => { if (e.target === modal) close(); });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape') close(); });
  events.on(openEvent, open);
  events.on(EVENTS.AUTH_CHANGED, () => { if (!isAuthenticated()) close(); });
  return { open, close };
}
