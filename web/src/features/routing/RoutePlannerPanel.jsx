import { useEffect, useState } from 'react';
import { renderInto } from '../../core/react-root.jsx';
import { Step1Places } from './Step1Places.jsx';
import { Step2Weights } from './Step2Weights.jsx';
import { Step3Actions } from './Step3Actions.jsx';

const STEPS = [
  { id: 1, label: '1. Miejsca' },
  { id: 2, label: '2. Wagi i unikanie' },
  { id: 3, label: '3. Wynik i akcje' }
];

export function RoutePlannerPanel({ panelEl, map, locateUserOnMap }) {
  const [step, setStep] = useState(1);
  const [mode, setMode] = useState('ab');

  useEffect(() => {
    if (!panelEl) return;
    const setVis = (sel, show) => {
      const el = panelEl.querySelector(sel);
      if (el) el.style.display = show ? '' : 'none';
    };

    setVis('.route-list-section', step === 1);
    setVis('#route-start-suggestions', step === 1 && mode === 'ab');
    setVis('.route-import-box', step === 1 && mode === 'ab');
    setVis('#route-recreation-generator-section', step === 1 && mode === 'recreation');
    setVis('#route-prefs-details', step === 2);
    setVis('#route-avoid-section', step === 2);
    setVis('.route-quick-actions-row', step === 1 || step === 2);
    setVis('#route-alternatives-container', step === 3);
    setVis('#route-planner-stats', step === 3);
    setVis('.route-planner-actions', step === 3);
  }, [panelEl, step, mode]);

  const handleUseMyLocation = () => {
    if (typeof locateUserOnMap === 'function') locateUserOnMap();
    panelEl?.querySelector('#btn-route-use-my-loc')?.click();
  };

  const handlePickOnMap = () => {
    if (!map || typeof map.once !== 'function') return;
    const canvas = map.getCanvas?.();
    const prev = canvas ? canvas.style.cursor : '';
    if (canvas) canvas.style.cursor = 'crosshair';
    map.once('click', (e) => {
      if (canvas) canvas.style.cursor = prev;
      const inp = panelEl?.querySelector('#inp-recreation-start');
      if (inp && e?.lngLat) {
        inp.value = `${e.lngLat.lat.toFixed(5)}, ${e.lngLat.lng.toFixed(5)}`;
      }
    });
  };

  const handleSearchStart = (query) => {
    const firstInput = panelEl?.querySelector('#route-planner-stops input[type="text"], #route-planner-stops input');
    if (firstInput) {
      firstInput.value = query;
      firstInput.dispatchEvent(new Event('input', { bubbles: true }));
    }
  };

  return (
    <div id="route-wizard-container" style={{ marginBottom: '10px' }}>
      <div className="left-panel-tabs" role="tablist" aria-label="Kroki kreatora trasy" style={{ padding: '4px 0 8px', background: 'transparent' }}>
        {STEPS.map((s) => (
          <button
            key={s.id}
            type="button"
            role="tab"
            id={`btn-route-step-${s.id}`}
            aria-selected={step === s.id}
            className={`left-panel-tab${step === s.id ? ' is-active' : ''}`}
            onClick={() => setStep(s.id)}
          >
            {s.label}
          </button>
        ))}
      </div>

      {step === 1 && (
        <Step1Places
          mode={mode}
          onModeChange={setMode}
          onUseMyLocation={handleUseMyLocation}
          onPickOnMap={handlePickOnMap}
          onSearchStart={handleSearchStart}
        />
      )}
      {step === 2 && <Step2Weights onPrev={() => setStep(1)} onNext={() => setStep(3)} />}
      {step === 3 && <Step3Actions onPrev={() => setStep(2)} />}
    </div>
  );
}

export function mountRoutePlannerWizard(panelEl, { map, locateUserOnMap } = {}) {
  if (!panelEl) return;
  const host = panelEl.querySelector('#route-wizard-shell');
  if (!host) return;
  renderInto(host, <RoutePlannerPanel panelEl={panelEl} map={map} locateUserOnMap={locateUserOnMap} />);
}
