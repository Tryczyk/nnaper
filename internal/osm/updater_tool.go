package osm

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Każdy przebieg pyosmium nakłada najwyżej maxDiffMB zmian (trzymanych w RAM), więc duże zaległości idą w kilku krokach.
const (
	maxDiffMB       = "512"
	maxUpdatePasses = 20
)

// updatePBF nakłada dostępne diffy na plik PBF i podmienia go atomowo. changed=false oznacza plik już aktualny.
func updatePBF(ctx context.Context, tool, pbfPath, baseURL string) (changed bool, err error) {
	// Narzędzia rozpoznają format po końcówce, dlatego plik tymczasowy też musi kończyć się na .osm.pbf.
	tmpPath := strings.TrimSuffix(pbfPath, ".osm.pbf") + ".update-tmp.osm.pbf"
	defer func() { _ = os.Remove(tmpPath) }()

	for range maxUpdatePasses {
		_ = os.Remove(tmpPath)
		var more bool
		if tool == "osmupdate" {
			err = runOsmupdate(ctx, pbfPath, tmpPath, baseURL)
		} else {
			more, err = runPyosmium(ctx, pbfPath, tmpPath, baseURL)
		}
		if err != nil {
			return changed, err
		}

		fresh, statErr := os.Stat(tmpPath)
		if errors.Is(statErr, os.ErrNotExist) {
			return changed, nil
		}
		current, curErr := os.Stat(pbfPath)
		if err := errors.Join(statErr, curErr); err != nil {
			return changed, fmt.Errorf("odczyt pliku PBF: %w", err)
		}
		// Diffy zmieniają ułamek danych; wyraźnie mniejszy wynik oznacza ucięty zapis.
		if fresh.Size() < current.Size()/2 {
			return changed, errors.New("plik wyjściowy aktualizacji jest niekompletny")
		}
		if err := os.Rename(tmpPath, pbfPath); err != nil {
			return changed, fmt.Errorf("nie udało się podmienić pliku PBF: %w", err)
		}
		changed = true
		if !more {
			return changed, nil
		}
	}
	return changed, nil
}

var mismatchURLRe = regexp.MustCompile(`points to replication server:\s+(\S+)`)

func replicationURLFromMismatch(output string) string {
	if m := mismatchURLRe.FindStringSubmatch(output); m != nil {
		return m[1]
	}
	return ""
}

func sameHost(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	return errA == nil && errB == nil && ua.Host != "" && strings.EqualFold(ua.Host, ub.Host)
}

func runTool(ctx context.Context, name string, args ...string) (output string, exitCode int, err error) {
	raw, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	output = string(raw)
	log.Printf("[OSM UPDATER] Wynik wykonania %s:\n%s", name, output)
	if ctx.Err() != nil {
		return output, -1, fmt.Errorf("aktualizacja %s przerwana: %w", name, ctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return output, exitErr.ExitCode(), nil
	}
	if err != nil {
		return output, -1, fmt.Errorf("nie udało się uruchomić %s: %w", name, err)
	}
	return output, 0, nil
}

func runOsmupdate(ctx context.Context, pbfPath, tmpPath, baseURL string) error {
	const upToDate = 21
	_, code, err := runTool(ctx, "osmupdate", pbfPath, tmpPath, "--base-url="+baseURL, "--day", "-v")
	if err != nil {
		return err
	}
	if code != 0 && code != upToDate {
		return fmt.Errorf("aktualizacja osmupdate zakończona błędem (kod %d)", code)
	}
	return nil
}

// runPyosmium zwraca more=true, gdy serwer ma dalsze diffy ponad limit jednego przebiegu (kod wyjścia 1).
func runPyosmium(ctx context.Context, pbfPath, tmpPath, baseURL string) (more bool, err error) {
	args := []string{"-v", "--size", maxDiffMB, "--server", baseURL, "-o", tmpPath}
	output, code, err := runTool(ctx, "pyosmium-up-to-date", append(args, pbfPath)...)
	if err != nil {
		return false, err
	}
	if code == 2 && strings.Contains(output, "--ignore-osmosis-headers") {
		// Nagłówek PBF wskazuje inny adres niż OSM_UPDATE_BASE_URL. Ten sam host = wydawca przeniósł katalog
		// (Geofabrik: poland-updates → poland/updates), więc używamy adresu z pliku. Inny host = świadomie wybrany mirror.
		retry := append(args, "--ignore-osmosis-headers", pbfPath)
		if headerURL := replicationURLFromMismatch(output); sameHost(headerURL, baseURL) {
			retry = []string{"-v", "--size", maxDiffMB, "--server", headerURL, "-o", tmpPath, pbfPath}
		}
		output, code, err = runTool(ctx, "pyosmium-up-to-date", retry...)
		if err != nil {
			return false, err
		}
	}
	switch {
	case strings.Contains(output, "Error during diff download"):
		// pyosmium zgłasza wtedy także "No new updates found", a to nie jest aktualny plik.
		return false, errors.New("nie udało się pobrać diffów OSM z serwera replikacji")
	case code == 0:
		return false, nil
	case code == 1:
		if _, statErr := os.Stat(tmpPath); statErr == nil {
			return true, nil
		}
	case code == 3 && strings.Contains(output, "No new updates found"):
		return false, nil
	case code == 3 && strings.Contains(output, "more than 3 months old"):
		return false, errors.New("plik PBF jest starszy niż 90 dni — pobierz świeży plik z Geofabrik")
	}
	return false, fmt.Errorf("aktualizacja pyosmium-up-to-date zakończona błędem (kod %d)", code)
}
