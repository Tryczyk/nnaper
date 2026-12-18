package discovery

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"nnaper/internal/auth"
	"nnaper/internal/osm"
)

type osmLevelTotals struct {
	TotalUnits     int64
	TotalLengthM   float64
	HasFullOSMData bool
}

type osmDatasetStats struct {
	Signature       string
	FileName        string
	AdminUnitsCount int64
	StreetsCount    int64
	EdgesCount      int64
	HasRealUnits    bool
	StreetsTotalLen float64
	LevelTotals     map[int]osmLevelTotals
	CachedAt        time.Time
}

// Service provides 9-level discovery coverage calculation and HTTP endpoints.
type Service struct {
	pool       *pgxpool.Pool
	pbfPath    string
	osmStatsMu sync.RWMutex
	osmStats   *osmDatasetStats
}

// NewService constructs a discovery Service backed by pool and optional pbfPath metadata.
func NewService(pool *pgxpool.Pool, pbfPath string) *Service {
	return &Service{pool: pool, pbfPath: pbfPath}
}

// HandleOverview handles GET /api/discovery/overview.
func (s *Service) HandleOverview(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ResolveUser(r, s.pool)
	if err != nil || user == nil {
		writeDetailError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	profileID, profileLabel, ok, statusCode, msg := s.resolveProfileScope(r, user.UserID)
	if !ok {
		writeDetailError(w, statusCode, msg)
		return
	}

	ctx := r.Context()
	if osm.IsBoundariesIndexing() {
		writeJSON(w, http.StatusOK, s.indexingOverviewResponse(profileLabel))
		return
	}
	if err := EnsureUserCoverageFresh(ctx, s.pool, user.UserID, profileID); err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd przeliczania pokrycia dróg.")
		return
	}

	resp, err := s.queryOverview(ctx, user.UserID, profileID, profileLabel)
	if err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd pobierania podsumowania odkrycia.")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleUnits handles GET /api/discovery/units.
func (s *Service) HandleUnits(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ResolveUser(r, s.pool)
	if err != nil || user == nil {
		writeDetailError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	q := r.URL.Query()
	levelRaw := strings.TrimSpace(q.Get("level"))
	if levelRaw == "" {
		levelRaw = LevelWorld
	}
	reqLevel, ok := ParseLevel(levelRaw)
	if !ok {
		writeDetailError(w, http.StatusBadRequest, "Nieprawidłowy poziom hierarchii.")
		return
	}

	var parentID *int64
	if rawParent := strings.TrimSpace(q.Get("parent_id")); rawParent != "" {
		parsed, parseErr := strconv.ParseInt(rawParent, 10, 64)
		if parseErr != nil || parsed <= 0 {
			writeDetailError(w, http.StatusBadRequest, "Nieprawidłowy identyfikator jednostki nadrzędnej.")
			return
		}
		parentID = &parsed
	}

	profileID, _, ok, statusCode, msg := s.resolveProfileScope(r, user.UserID)
	if !ok {
		writeDetailError(w, statusCode, msg)
		return
	}

	searchText := strings.TrimSpace(q.Get("q"))
	qNorm := osm.FoldPolish(searchText)
	visitedOnly := strings.EqualFold(strings.TrimSpace(q.Get("visited_only")), "true")
	sortMode := parseSortMode(q.Get("sort"), qNorm != "")
	limit := parseClampedInt(q.Get("limit"), 50, 1, 200)
	offset := parseClampedInt(q.Get("offset"), 0, 0, 1_000_000_000)

	ctx := r.Context()
	if osm.IsBoundariesIndexing() {
		writeJSON(w, http.StatusOK, UnitsResponse{
			Level:       reqLevel.Level,
			LevelLabel:  reqLevel.Label,
			Breadcrumbs: []UnitRef{},
			Items:       []DiscoveryItem{},
			Limit:       limit,
			Offset:      offset,
		})
		return
	}
	var parentMeta *parentScopeMeta
	var breadcrumbs []UnitRef
	if parentID != nil {
		var found bool
		parentMeta, breadcrumbs, found, err = s.loadParentAndBreadcrumbs(ctx, *parentID)
		if err != nil {
			writeDetailError(w, http.StatusInternalServerError, "Błąd odczytu jednostki nadrzędnej.")
			return
		}
		if !found {
			writeDetailError(w, http.StatusNotFound, "Jednostka nadrzędna nie została znaleziona.")
			return
		}
		if parentMeta.Order >= reqLevel.Order {
			writeDetailError(w, http.StatusBadRequest, "Wybrany poziom musi być niższy niż poziom jednostki nadrzędnej.")
			return
		}
	}

	if err := EnsureUserCoverageFresh(ctx, s.pool, user.UserID, profileID); err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd przeliczania pokrycia dróg.")
		return
	}

	var resp *UnitsResponse
	if reqLevel.Level == LevelStreet {
		resp, err = s.queryUnitsStreet(ctx, user.UserID, profileID, parentMeta, qNorm, visitedOnly, sortMode, limit, offset)
	} else {
		resp, err = s.queryUnitsAdmin(ctx, user.UserID, profileID, reqLevel, parentMeta, qNorm, visitedOnly, sortMode, limit, offset)
	}
	if err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd pobierania jednostek odkrycia.")
		return
	}

	resp.Level = reqLevel.Level
	resp.LevelLabel = reqLevel.Label
	if parentMeta != nil {
		resp.Parent = &parentMeta.UnitRef
	}
	if breadcrumbs == nil {
		breadcrumbs = []UnitRef{}
	}
	resp.Breadcrumbs = breadcrumbs
	resp.Limit = limit
	resp.Offset = offset

	if next, hasNext := NextLevel(reqLevel.Order); hasNext {
		nl := next.Level
		nll := next.Label
		resp.NextLevel = &nl
		resp.NextLevelLabel = &nll
	}

	if reqLevel.Order >= 4 && reqLevel.Order <= 8 && parentMeta != nil &&
		resp.Summary.TotalUnits == 0 && resp.Total == 0 && parentMeta.TotalStreetsCount > 0 {
		resp.FallbackStreetAvailable = true
		reason := "no_child_units"
		if reqLevel.Level == LevelDistrict {
			reason = "no_districts_in_locality"
		}
		resp.EmptyReason = &reason
	}

	if resp.Items == nil {
		resp.Items = []DiscoveryItem{}
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleSearch handles GET /api/discovery/search.
func (s *Service) HandleSearch(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ResolveUser(r, s.pool)
	if err != nil || user == nil {
		writeDetailError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	q := r.URL.Query()
	levelRaw := strings.TrimSpace(q.Get("level"))
	levelKey := "all"
	if levelRaw != "" && !strings.EqualFold(levelRaw, "all") {
		li, ok := ParseLevel(levelRaw)
		if !ok {
			writeDetailError(w, http.StatusBadRequest, "Nieprawidłowy poziom wyszukiwania.")
			return
		}
		levelKey = li.Level
	}

	profileID, _, ok, statusCode, msg := s.resolveProfileScope(r, user.UserID)
	if !ok {
		writeDetailError(w, statusCode, msg)
		return
	}

	searchRaw := strings.TrimSpace(q.Get("q"))
	qNorm := osm.FoldPolish(searchRaw)
	visitedOnly := strings.EqualFold(strings.TrimSpace(q.Get("visited_only")), "true")
	limit := parseClampedInt(q.Get("limit"), 30, 1, 100)
	offset := parseClampedInt(q.Get("offset"), 0, 0, 1_000_000_000)

	if qNorm == "" || osm.IsBoundariesIndexing() {
		writeJSON(w, http.StatusOK, SearchResponse{
			Q:      searchRaw,
			Level:  levelKey,
			Total:  0,
			Limit:  limit,
			Offset: offset,
			Items:  []DiscoveryItem{},
		})
		return
	}

	ctx := r.Context()
	if err := EnsureUserCoverageFresh(ctx, s.pool, user.UserID, profileID); err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd przeliczania pokrycia dróg.")
		return
	}

	resp, err := s.querySearch(ctx, user.UserID, profileID, searchRaw, qNorm, levelKey, visitedOnly, limit, offset)
	if err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd wyszukiwania w hierarchii odkrycia.")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// HandleRefresh handles POST /api/discovery/refresh.
func (s *Service) HandleRefresh(w http.ResponseWriter, r *http.Request) {
	user, err := auth.ResolveUser(r, s.pool)
	if err != nil || user == nil {
		writeDetailError(w, http.StatusUnauthorized, "Wymagane logowanie.")
		return
	}

	profileID, _, ok, statusCode, msg := s.resolveProfileScope(r, user.UserID)
	if !ok {
		writeDetailError(w, statusCode, msg)
		return
	}

	if osm.IsBoundariesIndexing() {
		writeDetailError(w, http.StatusConflict, "Trwa indeksowanie granic OSM. Spróbuj ponownie za chwilę.")
		return
	}

	count, err := RefreshUserCoverage(r.Context(), s.pool, user.UserID, profileID)
	if err != nil {
		writeDetailError(w, http.StatusInternalServerError, "Błąd odświeżania pokrycia dróg.")
		return
	}

	writeJSON(w, http.StatusOK, RefreshResponse{
		Status:            "ok",
		RefreshedProfiles: count,
	})
}

func (s *Service) resolveProfileScope(r *http.Request, userID string) (profileID, profileLabel string, ok bool, statusCode int, errMsg string) {
	raw := strings.TrimSpace(r.URL.Query().Get("profile_id"))
	if raw == "" || strings.EqualFold(raw, "all") || raw == "__all__" {
		return "", "all", true, http.StatusOK, ""
	}
	if !isValidUUID(raw) {
		return "", "", false, http.StatusNotFound, "Profil nie został znaleziony."
	}
	if s.pool == nil {
		return "", "", false, http.StatusInternalServerError, "Brak połączenia z bazą danych."
	}
	var owned bool
	err := s.pool.QueryRow(r.Context(), `
		SELECT EXISTS(SELECT 1 FROM profiles WHERE profile_id = $1::uuid AND user_id = $2::uuid);
	`, raw, userID).Scan(&owned)
	if err != nil {
		return "", "", false, http.StatusInternalServerError, "Błąd weryfikacji profilu."
	}
	if !owned {
		return "", "", false, http.StatusNotFound, "Profil nie został znaleziony."
	}
	return raw, raw, true, http.StatusOK, ""
}

func parseSortMode(raw string, hasSearch bool) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "coverage_desc", "coverage_asc", "covered_desc", "length_desc", "name_asc":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		if hasSearch {
			return "name_asc"
		}
		return "coverage_desc"
	}
}

func parseClampedInt(raw string, defVal, minVal, maxVal int) int {
	if strings.TrimSpace(raw) == "" {
		return defVal
	}
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return defVal
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeDetailError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}
