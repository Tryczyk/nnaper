package parser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

type Engine struct {
	db          *DBClient
	osrm        *OSRMClient
	concurrency int
	chunkSize   int
}

func NewEngine(db *DBClient, osrmURL string, concurrency, chunkSize int) *Engine {
	if concurrency <= 0 {
		concurrency = 16
	}
	if chunkSize <= 0 {
		chunkSize = 100
	}
	return &Engine{
		db:          db,
		osrm:        NewOSRMClient(osrmURL, concurrency*2),
		concurrency: concurrency,
		chunkSize:   chunkSize,
	}
}

type ParseOptions struct {
	FilePath          string
	ProfileID         string
	SnapToRoads       bool
	Filters           NMEAFilterOptions
	UseDefaultFilters bool
	OnProgress        func(ProgressEvent)
	AbortCheck        func() bool
}

type ParseStats struct {
	Lines      int64
	Epochs     int64
	Satellites int64
	Duration   time.Duration
}

func isLikelyCSVSample(sample string) bool {
	s := strings.TrimPrefix(strings.ToLower(sample), "\ufeff")
	if !strings.Contains(s, ",") && !strings.Contains(s, ";") {
		return false
	}
	for _, kw := range []string{"lat", "latitude", "szerokosc", "szerokość"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// ParseFile returns the statistics together with an error when it stops after saving some batches.
func (e *Engine) ParseFile(ctx context.Context, opts ParseOptions) (*ParseStats, error) {
	fileInfo, err := os.Stat(opts.FilePath)
	if err != nil {
		return nil, fmt.Errorf("błąd odczytu informacji o pliku: %w", err)
	}
	totalBytes := fileInfo.Size()

	file, err := os.Open(opts.FilePath)
	if err != nil {
		return nil, fmt.Errorf("błąd otwarcia pliku: %w", err)
	}
	defer file.Close()

	var totalEpochs int64
	var totalSats int64
	var totalLines int64
	startTime := time.Now()

	progressCallback := func(p ProgressEvent) {
		p.Filename = filepath.Base(opts.FilePath)
		p.Epochs = atomic.LoadInt64(&totalEpochs)
		p.Satellites = atomic.LoadInt64(&totalSats)
		if p.Lines > 0 {
			atomic.StoreInt64(&totalLines, p.Lines)
		}
		if opts.OnProgress != nil {
			opts.OnProgress(p)
		}
	}

	batchHandler := func(batch []*Epoch) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if opts.AbortCheck != nil && opts.AbortCheck() {
			return fmt.Errorf("zadanie przerwane przez użytkownika")
		}

		if opts.SnapToRoads {
			e.osrm.SnapBatch(ctx, batch, e.chunkSize, e.concurrency, opts.AbortCheck)
		} else {
			for _, ep := range batch {
				ep.GeomSnapped = ep.GeomWKT
			}
		}

		if ctx.Err() != nil {
			return ctx.Err()
		}
		if opts.AbortCheck != nil && opts.AbortCheck() {
			return fmt.Errorf("zadanie przerwane przez użytkownika")
		}

		if err := e.db.SaveBatch(ctx, batch); err != nil {
			return err
		}

		atomic.AddInt64(&totalEpochs, int64(len(batch)))
		var satsInBatch int64
		for _, ep := range batch {
			satsInBatch += int64(len(ep.Satellites))
		}
		atomic.AddInt64(&totalSats, satsInBatch)
		return nil
	}

	sample := make([]byte, 2048)
	n, readErr := file.Read(sample)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, fmt.Errorf("błąd odczytu nagłówka pliku: %w", readErr)
	}
	if _, seekErr := file.Seek(0, io.SeekStart); seekErr != nil {
		return nil, fmt.Errorf("błąd przewijania pliku: %w", seekErr)
	}

	sampleStr := strings.ToLower(string(sample[:n]))
	ext := strings.ToLower(filepath.Ext(opts.FilePath))

	isNMEA := strings.Contains(sampleStr, "$gp") || strings.Contains(sampleStr, "$gn") ||
		strings.Contains(sampleStr, "$gl") || strings.Contains(sampleStr, "$ga") ||
		strings.Contains(sampleStr, "$gb") || strings.Contains(sampleStr, "$bd")

	filters := opts.Filters
	if opts.UseDefaultFilters {
		filters = DefaultNMEAFilterOptions()
	}

	switch {
	case ext == ".gpx" || strings.Contains(sampleStr, "<gpx"):
		err = ParseGPXStream(file, opts.ProfileID, totalBytes, batchHandler, progressCallback)
	case isNMEA || ext == ".nmea":
		// Do NOT seed lastTime from DB: uploading historical/older files would compute dtSec < 0!
		nmeaParser := NewNMEAParserWithFilters(opts.ProfileID, filters, nil, 0, 0, totalBytes)
		err = nmeaParser.ParseStream(file, batchHandler, progressCallback)
	case ext == ".csv" || isLikelyCSVSample(sampleStr):
		err = ParseCSVStreamWithFilters(file, opts.ProfileID, filters, totalBytes, batchHandler, progressCallback)
	default:
		nmeaParser := NewNMEAParserWithFilters(opts.ProfileID, filters, nil, 0, 0, totalBytes)
		err = nmeaParser.ParseStream(file, batchHandler, progressCallback)
	}

	elapsed := time.Since(startTime)
	stats := &ParseStats{
		Lines:      atomic.LoadInt64(&totalLines),
		Epochs:     atomic.LoadInt64(&totalEpochs),
		Satellites: atomic.LoadInt64(&totalSats),
		Duration:   elapsed,
	}
	if err != nil {
		return stats, err // zapisane wcześniej paczki zostają w bazie
	}

	if opts.OnProgress != nil {
		opts.OnProgress(ProgressEvent{
			Type:       "done",
			Stage:      "done",
			Percent:    100,
			Filename:   filepath.Base(opts.FilePath),
			Epochs:     stats.Epochs,
			Satellites: stats.Satellites,
			Lines:      stats.Lines,
			ETAStr:     "00:00",
			SpeedMbS:   0,
			Message:    fmt.Sprintf("Pomyślnie przetworzono i zapisano %d epok w %.1fs", stats.Epochs, elapsed.Seconds()),
		})
	}

	return stats, nil
}
