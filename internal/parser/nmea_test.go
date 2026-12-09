package parser

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"
)

func TestDDMToDD(t *testing.T) {
	dd, ok := DDMToDD("5421.1234", "N")
	if !ok {
		t.Fatalf("expected ok=true for valid DDM")
	}
	expected := 54.0 + (21.1234 / 60.0)
	if math.Abs(dd-expected) > 1e-6 {
		t.Errorf("got %f, want %f", dd, expected)
	}

	dd, ok = DDMToDD("01830.5000", "E")
	if !ok {
		t.Fatalf("expected ok=true for valid DDM")
	}
	expected = 18.0 + (30.5 / 60.0)
	if math.Abs(dd-expected) > 1e-6 {
		t.Errorf("got %f, want %f", dd, expected)
	}

	if dd, ok = DDMToDD("5421.1234", "S"); !ok || dd >= 0 {
		t.Errorf("expected negative dd for South, got %f", dd)
	}
	if dd, ok = DDMToDD("01830.5000", "W"); !ok || dd >= 0 {
		t.Errorf("expected negative dd for West, got %f", dd)
	}

	// Reject invalid inputs, NaN/Inf, minutes >= 60, negative DDM, bad hemisphere
	for _, tc := range [][2]string{
		{"", "N"},
		{"abc", "N"},
		{"+Inf", "N"},
		{"NaN", "N"},
		{"-5421.12", "N"},
		{"5465.0000", "N"}, // 65 minutes >= 60
		{"9500.0000", "N"}, // > 90 lat
		{"5421.1234", "X"}, // invalid dir
	} {
		if _, ok := DDMToDD(tc[0], tc[1]); ok {
			t.Errorf("expected ok=false for DDMToDD(%q, %q)", tc[0], tc[1])
		}
	}
}

func TestParseNMEATimeAndDate(t *testing.T) {
	h, m, s, nanos, ok := ParseNMEATime("123456.789")
	if !ok || h != 12 || m != 34 || s != 56 || nanos != 789000000 {
		t.Fatalf("unexpected time parse: %d:%d:%d.%d ok=%v", h, m, s, nanos, ok)
	}
	if _, _, _, _, ok := ParseNMEATime("250000"); ok {
		t.Fatal("expected invalid hour 25")
	}
	if _, _, _, _, ok := ParseNMEATime("12"); ok {
		t.Fatal("expected short time rejected")
	}

	year, mo, d, ok := ParseNMEADate("151126")
	if !ok || year != 2026 || mo != 11 || d != 15 {
		t.Fatalf("unexpected date parse: %d-%02d-%02d ok=%v", year, mo, d, ok)
	}
	if year, _, _, ok = ParseNMEADate("010199"); !ok || year != 1999 {
		t.Fatalf("expected 1999, got %d ok=%v", year, ok)
	}
	if _, _, _, ok := ParseNMEADate("310226"); ok {
		t.Fatal("Feb 31 must be rejected")
	}
}

func TestVerifyNMEAChecksum(t *testing.T) {
	valid := "$GPGGA,123519,4807.038,N,01131.000,E,1,08,0.9,545.4,M,46.9,M,,*47"
	if !VerifyNMEAChecksum(valid) {
		t.Fatal("expected valid checksum")
	}
	corrupted := "$GPGGA,123519,4807.038,N,01131.000,E,1,08,0.9,545.4,M,46.9,M,,*48"
	if VerifyNMEAChecksum(corrupted) {
		t.Fatal("expected corrupted checksum rejected")
	}
}

func TestNMEAParserStream(t *testing.T) {
	nmeaData := `$GPRMC,123519,A,5421.1234,N,01830.5000,E,022.4,084.4,230326,003.1,W*6A
$GPGGA,123519,5421.1234,N,01830.5000,E,1,08,0.9,54.2,M,46.9,M,,*47
$GPGSV,1,1,04,02,45,120,42,05,30,060,38,09,15,210,35,12,60,300,45*79
$GLGSV,1,1,01,65,40,180,39*60
$GPRMC,123520,A,5421.1500,N,01830.5200,E,025.1,085.0,230326,003.1,W*6B
$GPGGA,123520,5421.1500,N,01830.5200,E,1,08,0.9,55.0,M,46.9,M,,*46
`
	p := NewNMEAParserWithFilters("test-profile", DefaultNMEAFilterOptions(), nil, 0, 0, int64(len(nmeaData)))
	var receivedEpochs []*Epoch
	if err := p.ParseStream(bytes.NewReader([]byte(nmeaData)), func(batch []*Epoch) error {
		receivedEpochs = append(receivedEpochs, batch...)
		return nil
	}, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(receivedEpochs) != 2 {
		t.Fatalf("expected 2 epochs, got %d", len(receivedEpochs))
	}
	// Multi-constellation GSV: 4 GPS + 1 GLONASS = 5 satellites preserved!
	if len(receivedEpochs[0].Satellites) != 5 {
		t.Errorf("expected 5 multi-constellation satellites, got %d", len(receivedEpochs[0].Satellites))
	}
}

func TestNMEAFilterTogglesMultiEpochSpeedDisable(t *testing.T) {
	// Two epochs 1 second apart jumping ~50km (~180,000 km/h) with 2 satellites
	nmeaData := `$GPRMC,123519,A,5421.1234,N,01830.5000,E,000.0,084.4,230326,003.1,W*6A
$GPGGA,123519,5421.1234,N,01830.5000,E,1,02,0.9,54.2,M,46.9,M,,*47
$GPRMC,123520,A,5445.0000,N,01845.0000,E,000.0,084.4,230326,003.1,W*6A
$GPGGA,123520,5445.0000,N,01845.0000,E,1,02,0.9,54.2,M,46.9,M,,*47
`
	fDisabled := DefaultNMEAFilterOptions()
	fDisabled.EnableSatellites = false
	fDisabled.EnableMaxSpeed = false
	p := NewNMEAParserWithFilters("test", fDisabled, nil, 0, 0, int64(len(nmeaData)))
	var got []*Epoch
	_ = p.ParseStream(bytes.NewReader([]byte(nmeaData)), func(batch []*Epoch) error {
		got = append(got, batch...)
		return nil
	}, nil)
	if len(got) != 2 {
		t.Fatalf("expected BOTH epochs when EnableMaxSpeed=false, got %d", len(got))
	}
}

func TestNMEAMidnightRolloverAndOutOfOrder(t *testing.T) {
	// First point at 23:59:59, second point dateless GGA at 00:00:01 -> must roll over to next day!
	nmeaData := `$GPRMC,235959,A,5421.1234,N,01830.5000,E,010.0,084.4,230326,003.1,W*6A
$GPGGA,000001,5421.1300,N,01830.5050,E,1,08,0.9,54.2,M,46.9,M,,*47
`
	p := NewNMEAParserWithFilters("test", DefaultNMEAFilterOptions(), nil, 0, 0, int64(len(nmeaData)))
	var got []*Epoch
	_ = p.ParseStream(bytes.NewReader([]byte(nmeaData)), func(batch []*Epoch) error {
		got = append(got, batch...)
		return nil
	}, nil)
	if len(got) != 2 {
		t.Fatalf("expected 2 epochs across midnight rollover, got %d", len(got))
	}
	if got[1].Timestamp == nil || got[1].Timestamp.Day() != 24 {
		t.Fatalf("expected day rollover to March 24, got %v", got[1].Timestamp)
	}

	// Out-of-order historical point should NOT drop subsequent points
	newer := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	olderData := `$GPRMC,100000,A,5421.1234,N,01830.5000,E,010.0,084.4,010126,003.1,W*6A
$GPRMC,100005,A,5421.1400,N,01830.5100,E,010.0,084.4,010126,003.1,W*6A
`
	pHist := NewNMEAParserWithFilters("test", DefaultNMEAFilterOptions(), &newer, 54.35, 18.50, int64(len(olderData)))
	var histGot []*Epoch
	_ = pHist.ParseStream(bytes.NewReader([]byte(olderData)), func(batch []*Epoch) error {
		histGot = append(histGot, batch...)
		return nil
	}, nil)
	if len(histGot) != 2 {
		t.Fatalf("historical out-of-order NMEA must keep all 2 epochs, got %d", len(histGot))
	}
}

func TestCSVParserBOMQuotesAndNaN(t *testing.T) {
	csvData := "\ufeff\"szerokość\";\"długość\";\"wysokość\";\"g_x\"\n\"54,3520\";\"18,5083\";\"12,5\";\"0,15\"\nNaN;18.5;10;0\n95.0;18.5;10;0\n"
	var got []*Epoch
	if err := ParseCSVStream(strings.NewReader(csvData), "p1", int64(len(csvData)), func(batch []*Epoch) error {
		got = append(got, batch...)
		return nil
	}, nil); err != nil {
		t.Fatalf("CSV parse failed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 valid CSV row (skipping NaN and lat=95), got %d", len(got))
	}
	if got[0].GX == nil || math.Abs(*got[0].GX-0.15) > 1e-6 {
		t.Fatalf("expected decimal-comma g_x=0.15, got %v", got[0].GX)
	}
}

func TestGPXParserMissingAttrsAndValidation(t *testing.T) {
	gpx := `<?xml version="1.0"?><gpx><trk><trkseg>
		<trkpt><ele>10</ele></trkpt>
		<trkpt lat="999" lon="18.5"><ele>10</ele></trkpt>
		<trkpt lat="-23.5505" lon="-46.6333"><ele>760</ele><time>2026-05-01T12:00:00Z</time></trkpt>
	</trkseg></trk></gpx>`
	var got []*Epoch
	if err := ParseGPXStream(strings.NewReader(gpx), "p1", int64(len(gpx)), func(batch []*Epoch) error {
		got = append(got, batch...)
		return nil
	}, nil); err != nil {
		t.Fatalf("GPX parse failed: %v", err)
	}
	if len(got) != 1 || math.Abs(got[0].Lat-(-23.5505)) > 1e-4 {
		t.Fatalf("expected 1 valid Sao Paulo GPX point, got %+v", got)
	}
}

func TestNMEASpeedFromJumpNotData(t *testing.T) {
	nmeaData := `$GPRMC,123519,A,5421.1234,N,01830.5000,E,000.0,084.4,230326,003.1,W*6A
$GPGGA,123519,5421.1234,N,01830.5000,E,1,08,0.9,54.2,M,46.9,M,,*47
$GPRMC,123520,A,5421.1350,N,01830.5000,E,000.0,084.4,230326,003.1,W*6A
$GPGGA,123520,5421.1350,N,01830.5000,E,1,08,0.9,54.2,M,46.9,M,,*47
$GPRMC,123521,A,5445.0000,N,01845.0000,E,005.0,084.4,230326,003.1,W*6A
$GPGGA,123521,5445.0000,N,01845.0000,E,1,08,0.9,54.2,M,46.9,M,,*47
$GPRMC,123522,V,5421.1400,N,01830.5000,E,010.0,084.4,230326,003.1,W*6A
$GPGGA,123522,5421.1400,N,01830.5000,E,1,08,0.9,54.2,M,46.9,M,,*47
`
	opts := DefaultNMEAFilterOptions()
	opts.MaxSpeedKmh = 250.0
	p := NewNMEAParserWithFilters("test-profile", opts, nil, 0, 0, int64(len(nmeaData)))

	var received []*Epoch
	if err := p.ParseStream(bytes.NewReader([]byte(nmeaData)), func(batch []*Epoch) error {
		received = append(received, batch...)
		return nil
	}, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(received) != 2 {
		t.Fatalf("expected 2 epochs, got %d", len(received))
	}
	if received[0].SpeedKmh != 0 {
		t.Errorf("expected ep1 speed=0, got %f", received[0].SpeedKmh)
	}
	if received[1].SpeedKmh < 50 || received[1].SpeedKmh > 100 {
		t.Errorf("expected ep2 speed from jump ~77 km/h, got %f", received[1].SpeedKmh)
	}
}
