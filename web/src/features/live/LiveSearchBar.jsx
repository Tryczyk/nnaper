export function LiveSearchBar() {
  return (
    <div className="live-center-search-wrap">
      <input
        type="search"
        id="live-center-search"
        className="live-center-search-input"
        placeholder="Szukaj lotniska (EPGD), portu, stacji PKP, szpitala SOR..."
        autoComplete="off"
        spellCheck={false}
      />
      <div id="live-center-search-results" className="live-center-search-results" />
    </div>
  );
}
