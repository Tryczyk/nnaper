export function Step3Actions({ onPrev }) {
  return (
    <div id="route-wizard-step3" style={{ display: 'flex', flexDirection: 'column', gap: '4px', marginBottom: '8px', fontSize: '11.5px', color: '#94a3b8' }}>
      <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
        <span>Zapis na koncie synchronizuje trasę w chmurze; zapis offline działa lokalnie bez sieci.</span>
        <button type="button" className="settings-mini-btn" onClick={onPrev}>Wstecz</button>
      </div>
    </div>
  );
}
