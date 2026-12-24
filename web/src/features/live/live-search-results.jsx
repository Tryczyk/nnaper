export function LiveSearchResults({ items, onPick }) {
  if (!items.length) {
    return <div className="led-empty">Brak wyników (włącz warstwę Kolej/Komunikacja, aby załadować lokalne przystanki).</div>;
  }
  return items.map((it, idx) => (
    <button type="button" className="live-search-item" key={idx} onClick={() => onPick(it)}>
      <span>{it.title}</span>
      <span className="live-search-kind">{it.kind}</span>
    </button>
  ));
}
