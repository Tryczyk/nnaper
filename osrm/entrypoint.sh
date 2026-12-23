#!/bin/sh
# Serwuje trasy OSRM i przebudowuje graf, gdy zmieni się plik PBF (np. po nocnej aktualizacji OSM).
# Stary graf działa przez cały czas budowania; przerwa trwa tylko tyle, co restart osrm-routed.
set -u

PBF="/data/${OSM_FILE_NAME:-poland.osm.pbf}"
BASE="${PBF%.osm.pbf}"
MARKER="$BASE.osrm.mldgr"
WORK=/tmp/osrm
CHECK_SECONDS="${OSRM_PBF_CHECK_SECONDS:-60}"
FAILED_MARK=/tmp/osrm-failed-pbf
SERVER=""

stop_server() {
  [ -n "$SERVER" ] || return 0
  kill -TERM "$SERVER" 2>/dev/null
  wait "$SERVER" 2>/dev/null
  SERVER=""
}

start_server() {
  osrm-routed --algorithm mld "$BASE.osrm" &
  SERVER=$!
}

is_stale() {
  [ -f "$PBF" ] && { [ ! -f "$MARKER" ] || [ "$PBF" -nt "$MARKER" ]; }
}

build_graph() {
  echo "[OSRM] Budowanie grafu dla $PBF..."
  rm -rf "$WORK" && mkdir -p "$WORK" || return 1
  local_pbf="$WORK/$(basename "$PBF")"
  local_base="${local_pbf%.osm.pbf}"
  cp -p "$PBF" "$local_pbf" &&
    touch -r "$local_pbf" "$WORK/source-time" &&
    osrm-extract -t 2 -p /opt/car.lua "$local_pbf" &&
    osrm-partition -t 2 "$local_base.osrm" &&
    osrm-customize -t 2 "$local_base.osrm" || return 1
  rm -f "$local_pbf"
}

# Marker .mldgr znika przed kopiowaniem i wraca ostatni: przerwane kopiowanie wymusi przebudowę.
# Dostaje czas źródłowego PBF, więc nowszy plik podmieniony w trakcie budowania nie zostanie pominięty.
install_graph() {
  local_base="$WORK/$(basename "$BASE")"
  rm -f "$MARKER"
  for f in "$local_base".osrm*; do
    [ "$f" = "$local_base.osrm.mldgr" ] || cp "$f" /data/ || return 1
  done
  cp "$local_base.osrm.mldgr" "$MARKER.tmp" &&
    touch -r "$WORK/source-time" "$MARKER.tmp" &&
    mv "$MARKER.tmp" "$MARKER" || return 1
  rm -rf "$WORK"
}

trap 'stop_server; exit 0' TERM INT

if [ -f "$MARKER" ]; then
  start_server
else
  build_graph && install_graph || { echo "[OSRM ERROR] Nie udało się zbudować grafu." >&2; exit 1; }
  start_server
fi

while kill -0 "$SERVER" 2>/dev/null; do
  if is_stale && ! { [ -f "$FAILED_MARK" ] && [ ! "$PBF" -nt "$FAILED_MARK" ]; }; then
    build_started=$(mktemp)
    touch -r "$PBF" "$build_started"
    if build_graph; then
      stop_server
      install_graph || { echo "[OSRM ERROR] Nie udało się zapisać grafu." >&2; exit 1; }
      start_server
      echo "[OSRM] Nowy graf jest aktywny."
    else
      echo "[OSRM ERROR] Przebudowa nieudana. Działa poprzedni graf; ponowienie po następnej zmianie PBF." >&2
      touch -r "$build_started" "$FAILED_MARK"
      rm -rf "$WORK"
    fi
    rm -f "$build_started"
  fi
  sleep "$CHECK_SECONDS" &
  wait $!
done

wait "$SERVER"
