import { useState } from 'react';

export function Step1Places({ mode, onModeChange, onUseMyLocation, onPickOnMap, onSearchStart }) {
  const [startQuery, setStartQuery] = useState('');

  return (
    <div id="route-wizard-step1" style={{ display: 'flex', flexDirection: 'column', gap: '8px', marginBottom: '8px' }}>
      <div className="left-panel-tabs" role="tablist" aria-label="Tryb planowania trasy" style={{ padding: 0, borderBottom: 'none', background: 'transparent' }}>
        <button
          type="button"
          role="tab"
          id="btn-route-mode-ab"
          aria-selected={mode === 'ab'}
          className={`left-panel-tab${mode === 'ab' ? ' is-active' : ''}`}
          onClick={() => onModeChange('ab')}
        >
          Trasa A → B
        </button>
        <button
          type="button"
          role="tab"
          id="btn-route-mode-rec"
          aria-selected={mode === 'recreation'}
          className={`left-panel-tab${mode === 'recreation' ? ' is-active' : ''}`}
          onClick={() => onModeChange('recreation')}
        >
          Trasa rekreacyjna
        </button>
      </div>

      {mode === 'recreation' && (
        <div
          id="route-recreation-start-box"
          style={{ display: 'flex', flexDirection: 'column', gap: '6px', padding: '8px', borderRadius: '6px', border: '1px solid #334155', background: '#0f172a' }}
        >
          <label style={{ fontSize: '11.5px', fontWeight: 600, color: '#cbd5e1' }} htmlFor="inp-recreation-start">
            Punkt startowy trasy rekreacyjnej
          </label>
          <div style={{ display: 'flex', gap: '6px' }}>
            <input
              id="inp-recreation-start"
              type="text"
              className="settings-dark-input"
              placeholder="Wpisz miasto lub adres startu..."
              value={startQuery}
              onChange={(e) => setStartQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && startQuery.trim()) onSearchStart?.(startQuery.trim());
              }}
            />
            <button
              type="button"
              id="btn-recreation-start-search"
              className="settings-mini-btn"
              onClick={() => startQuery.trim() && onSearchStart?.(startQuery.trim())}
            >
              Ustaw
            </button>
          </div>
          <div style={{ display: 'flex', gap: '6px', flexWrap: 'wrap' }}>
            <button type="button" id="btn-recreation-my-loc" className="settings-mini-btn" onClick={onUseMyLocation}>
              Moja lokalizacja
            </button>
            <button type="button" id="btn-recreation-pick-map" className="settings-mini-btn" onClick={onPickOnMap}>
              Wskaż na mapie
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
