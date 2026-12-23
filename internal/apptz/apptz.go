// Package apptz holds the time zone in which GPS tracks are grouped into days and hours.
// SQL reads the same value through the nnaper_tz() function.
package apptz

import (
	"sync/atomic"
	"time"
	_ "time/tzdata" // obrazy i hosty bez systemowej bazy stref
)

var current atomic.Pointer[time.Location]

// Set selects the application time zone by IANA name.
func Set(name string) error {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return err
	}
	current.Store(loc)
	return nil
}

// Location returns the application time zone, UTC until Set is called.
func Location() *time.Location {
	if loc := current.Load(); loc != nil {
		return loc
	}
	return time.UTC
}
