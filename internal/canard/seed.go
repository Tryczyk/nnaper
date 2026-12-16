package canard

// SeedDevice represents a verified baseline CANARD (GITD) enforcement record
// (OPP sections, gates, RedLight intersections/crossings) available even offline.
type SeedDevice struct {
	ExternalID  string
	Category    string // "speed_camera", "average_speed", "average_speed_point", "red_light"
	Subtype     string
	Name        string
	Locality    string
	Voivodeship string
	RoadRef     string
	Maxspeed    string
	DeviceModel string
	Direction   string
	CanardRef   string
	Coords      [][2]float64 // 1 pair for Point, >=2 pairs for LineString
}

// BaselineSeedDevices provides a curated baseline of active Polish CANARD (GITD)
// OPP sections and RedLight monitoring sites so the map has verified baseline
// coverage immediately even before an online Overpass sync completes.
var BaselineSeedDevices = []SeedDevice{
	// --- Pomorskie: Odcinkowe Pomiary Prędkości (OPP) ---
	{
		ExternalID: "canard-seed:opp:pomorskie-borcz-babi-dol", Category: "average_speed", Subtype: "section",
		Name: "OPP Borcz – Babi Dół", Locality: "Borcz – Babi Dół", Voivodeship: "pomorskie",
		RoadRef: "DK20", Maxspeed: "70", DeviceModel: "UnicamVELOCITY", Direction: "dwukierunkowy",
		Coords: [][2]float64{{18.2994, 54.3036}, {18.2738, 54.3168}},
	},
	{
		ExternalID: "canard-seed:opp:pomorskie-borowo", Category: "average_speed", Subtype: "section",
		Name: "OPP Borowo (ul. Gdańska)", Locality: "Borowo", Voivodeship: "pomorskie",
		RoadRef: "DW211", Maxspeed: "50", DeviceModel: "UnicamVELOCITY", Direction: "dwukierunkowy",
		Coords: [][2]float64{{18.3032, 54.3422}, {18.2794, 54.3469}},
	},
	{
		ExternalID: "canard-seed:opp:pomorskie-rekowo-gorne-reda", Category: "average_speed", Subtype: "section",
		Name: "OPP Rekowo Górne – Reda", Locality: "Rekowo Górne – Reda", Voivodeship: "pomorskie",
		RoadRef: "DW216", Maxspeed: "70", DeviceModel: "UnicamVELOCITY", Direction: "dwukierunkowy",
		Coords: [][2]float64{{18.341736, 54.619386}, {18.338606, 54.622046}, {18.341731, 54.626412}, {18.344571, 54.629901}, {18.344667, 54.633179}},
	},
	{
		ExternalID: "canard-seed:opp:pomorskie-a1-pelplin-swarozyn", Category: "average_speed", Subtype: "section",
		Name: "OPP A1 Pelplin – Swarożyn", Locality: "Pelplin – Swarożyn", Voivodeship: "pomorskie",
		RoadRef: "A1", Maxspeed: "140", DeviceModel: "Traxar / UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{18.6708, 53.9432}, {18.6852, 54.0278}},
	},
	// --- Krajowe kluczowe OPP (CANARD GITD) ---
	{
		ExternalID: "canard-seed:opp:a4-kostomloty-katy-wroclawskie", Category: "average_speed", Subtype: "section",
		Name: "OPP A4 Kostomłoty – Kąty Wrocławskie", Locality: "Kostomłoty – Kąty Wrocławskie", Voivodeship: "dolnośląskie",
		RoadRef: "A4", Maxspeed: "110", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{16.6152, 51.0315}, {16.7265, 51.0289}},
	},
	{
		ExternalID: "canard-seed:opp:s2-tunel-ursynow", Category: "average_speed", Subtype: "section",
		Name: "OPP S2 Tunel pod Ursynowem", Locality: "Warszawa", Voivodeship: "mazowieckie",
		RoadRef: "S2", Maxspeed: "80", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{21.0228, 52.1436}, {21.0574, 52.1449}},
	},
	{
		ExternalID: "canard-seed:opp:s8-warszawa-konotopa-bemowo", Category: "average_speed", Subtype: "section",
		Name: "OPP S8 Konotopa – Warszawa Bemowo", Locality: "Warszawa", Voivodeship: "mazowieckie",
		RoadRef: "S8", Maxspeed: "120", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{20.8588, 52.2266}, {20.9165, 52.2572}},
	},
	{
		ExternalID: "canard-seed:opp:s8-warszawa-labiszynska-marki", Category: "average_speed", Subtype: "section",
		Name: "OPP S8 Warszawa Łabiszyńska – Marki", Locality: "Warszawa – Marki", Voivodeship: "mazowieckie",
		RoadRef: "S8", Maxspeed: "120", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{21.0378, 52.2996}, {21.1066, 52.3135}},
	},
	{
		ExternalID: "canard-seed:opp:s7-tunel-zakopianka", Category: "average_speed", Subtype: "section",
		Name: "OPP S7 Tunel Zakopianka (Naprawa – Skomielna Biała)", Locality: "Naprawa – Skomielna Biała", Voivodeship: "małopolskie",
		RoadRef: "S7", Maxspeed: "100", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{19.9364, 49.6873}, {19.9372, 49.6691}},
	},
	{
		ExternalID: "canard-seed:opp:s7-falecice-nowy-gozd", Category: "average_speed", Subtype: "section",
		Name: "OPP S7 Falęcice – Nowy Gózd", Locality: "Białobrzegi", Voivodeship: "mazowieckie",
		RoadRef: "S7", Maxspeed: "120", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{20.9532, 51.6625}, {20.9718, 51.5472}},
	},
	{
		ExternalID: "canard-seed:opp:a1-ciechocinek-torun", Category: "average_speed", Subtype: "section",
		Name: "OPP A1 Nowy Ciechocinek – MOP Kałęczynek", Locality: "Ciechocinek", Voivodeship: "kujawsko-pomorskie",
		RoadRef: "A1", Maxspeed: "140", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{18.7426, 52.8854}, {18.7031, 52.9788}},
	},
	{
		ExternalID: "canard-seed:opp:s11-tarnowo-podgorne", Category: "average_speed", Subtype: "section",
		Name: "OPP S11 Tarnowo Podgórne – Poznań Ławica", Locality: "Tarnowo Podgórne", Voivodeship: "wielkopolskie",
		RoadRef: "S11", Maxspeed: "120", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{16.7165, 52.4631}, {16.7745, 52.4262}},
	},
	{
		ExternalID: "canard-seed:opp:tunel-swinoujscie", Category: "average_speed", Subtype: "section",
		Name: "OPP Tunel pod Świną (Świnoujście)", Locality: "Świnoujście", Voivodeship: "zachodniopomorskie",
		RoadRef: "DK93", Maxspeed: "50", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{14.2623, 53.8902}, {14.2896, 53.8891}},
	},
	{
		ExternalID: "canard-seed:opp:a2-konin-mop-leonia", Category: "average_speed", Subtype: "section",
		Name: "OPP A2 Konin – MOP Leonia", Locality: "Konin", Voivodeship: "wielkopolskie",
		RoadRef: "A2", Maxspeed: "140", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{18.2738, 52.1782}, {18.3991, 52.1745}},
	},
	{
		ExternalID: "canard-seed:opp:s14-pabianice-dobron", Category: "average_speed", Subtype: "section",
		Name: "OPP S14 Dobroń – Pabianice Północ", Locality: "Pabianice", Voivodeship: "łódzkie",
		RoadRef: "S14", Maxspeed: "120", DeviceModel: "UnicamVELOCITY 3", Direction: "dwukierunkowy",
		Coords: [][2]float64{{19.2932, 51.6352}, {19.3441, 51.6852}},
	},

	// --- Systemy RedLight CANARD GITD (skrzyżowania i przejazdy kolejowe) ---
	{
		ExternalID: "canard-seed:rl:miszewo-dk20", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Miszewo (DK20)", Locality: "Miszewo", Voivodeship: "pomorskie",
		RoadRef: "DK20", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{18.3932, 54.3911}},
	},
	{
		ExternalID: "canard-seed:rl:luzino-dk6", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Luzino (DW468 / d. DK6)", Locality: "Luzino", Voivodeship: "pomorskie",
		RoadRef: "DW468", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{18.1066, 54.5656}},
	},
	{
		ExternalID: "canard-seed:rl:mosty-lebork-dk6", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Mosty k. Lęborka", Locality: "Mosty", Voivodeship: "pomorskie",
		RoadRef: "DW468", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{17.7811, 54.5453}},
	},
	{
		ExternalID: "canard-seed:rl:gdansk-grunwaldzka-wykletych", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Gdańsk (al. Grunwaldzka / al. Żołnierzy Wyklętych)", Locality: "Gdańsk", Voivodeship: "pomorskie",
		RoadRef: "DW468", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{18.6024, 54.3821}},
	},
	{
		ExternalID: "canard-seed:rl:warszawa-radzyminska", Category: "red_light", Subtype: "rail_crossing",
		Name: "RedLight Warszawa ul. Szczera / przejazd kolejowy", Locality: "Warszawa", Voivodeship: "mazowieckie",
		RoadRef: "przejazd PKP", DeviceModel: "NeuroCar RedLight", Direction: "przejazd kolejowy",
		Coords: [][2]float64{{21.1325, 52.2644}},
	},
	{
		ExternalID: "canard-seed:rl:lodz-wlokniarzy-drewnowska", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Łódź (al. Włókniarzy / Drewnowska)", Locality: "Łódź", Voivodeship: "łódzkie",
		RoadRef: "DK91", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{19.4316, 51.7819}},
	},
	{
		ExternalID: "canard-seed:rl:krakow-tischnera-brozka", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Kraków (Tischnera / Brożka / Zakopiańska)", Locality: "Kraków", Voivodeship: "małopolskie",
		RoadRef: "DK7", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{19.9369, 50.0324}},
	},
	{
		ExternalID: "canard-seed:rl:wroclaw-swidnicka-podwale", Category: "red_light", Subtype: "rail_crossing",
		Name: "RedLight Wrocław (ul. Średzka / przejazd PKP)", Locality: "Wrocław", Voivodeship: "dolnośląskie",
		RoadRef: "DK94", DeviceModel: "NeuroCar RedLight", Direction: "przejazd kolejowy",
		Coords: [][2]float64{{16.8672, 51.1476}},
	},
	{
		ExternalID: "canard-seed:rl:poznan-komorniki", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Komorniki (ul. Poznańska / Głogowska)", Locality: "Komorniki", Voivodeship: "wielkopolskie",
		RoadRef: "DW196", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{16.8141, 52.3401}},
	},
	{
		ExternalID: "canard-seed:rl:bydgoszcz-fordonska", Category: "red_light", Subtype: "intersection",
		Name: "RedLight Bydgoszcz (Fordońska / Kamienna)", Locality: "Bydgoszcz", Voivodeship: "kujawsko-pomorskie",
		RoadRef: "DK80", DeviceModel: "NeuroCar RedLight", Direction: "skrzyżowanie",
		Coords: [][2]float64{{18.0462, 53.1243}},
	},
}
