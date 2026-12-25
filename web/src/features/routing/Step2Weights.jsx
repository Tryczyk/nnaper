export function Step2Weights({ onPrev, onNext }) {
  return (
    <div id="route-wizard-step2" style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', marginBottom: '8px', fontSize: '12px', color: '#94a3b8' }}>
      <span>Dostosuj suwaki wag (0–9) i punkty unikania poniżej.</span>
      <div style={{ display: 'flex', gap: '6px' }}>
        <button type="button" className="settings-mini-btn" onClick={onPrev}>Wstecz</button>
        <button type="button" className="settings-mini-btn" onClick={onNext}>Dalej</button>
      </div>
    </div>
  );
}
