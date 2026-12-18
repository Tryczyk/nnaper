package live

func defaultPolishGTFSFeeds() []gtfsFeedSpec {
	raw := []gtfsFeedSpec{
		// ---- KOLEJ (CAŁA POLSKA) ----
		{
			ID: "polish_trains", Name: "PKP Intercity / Polregio / Koleje Regionalne", City: "Cała Polska (Kolej)",
			Kind: "rail", URL: "https://mkuran.pl/gtfs/polish_trains.zip",
			BBox: BBox{14.0, 48.9, 24.3, 55.0},
		},
		{
			ID: "skm_trojmiasto", Name: "PKP SKM w Trójmieście", City: "Trójmiasto (SKM)",
			Kind: "rail", URL: "https://www.skm.pkp.pl/gtfs-mi-kpd.zip",
			BBox: BBox{17.70, 54.10, 18.75, 54.65},
		},
		{
			ID: "wkd", Name: "Warszawska Kolej Dojazdowa (WKD)", City: "Warszawa / Mazowsze",
			Kind: "rail", URL: "https://mkuran.pl/gtfs/wkd.zip",
			BBox: BBox{20.5, 52.0, 21.1, 52.3},
		},
		{
			ID: "koleje_slaskie", Name: "Koleje Śląskie", City: "Śląsk",
			Kind: "rail", URL: "https://github.com/gtfs-proxies/24-Koleje-Slaskie/releases/latest/download/24-Koleje-Slaskie.zip",
			BBox: BBox{18.1, 49.3, 20.1, 51.3},
		},
		{
			ID: "koleje_dolnoslaskie", Name: "Koleje Dolnośląskie", City: "Dolny Śląsk",
			Kind: "rail", URL: "https://github.com/gtfs-proxies/02-Koleje-Dolnoslaskie/releases/latest/download/02-Koleje-Dolnoslaskie.zip",
			BBox: BBox{14.8, 50.1, 18.2, 51.9},
		},
		{
			ID: "koleje_malopolskie", Name: "Koleje Małopolskie (Kolej + Autobusy ALD)", City: "Małopolska",
			Kind: "rail", URL: "http://kolejemalopolskie.com.pl/rozklady_jazdy/kml-ska-gtfs.zip",
			BBox: BBox{19.0, 49.1, 21.5, 50.6},
		},

		// ---- DALEKOBIEŻNE AUTOKARY & PKS / REGIONALNE ----
		{
			ID: "flixbus_pl", Name: "FlixBus / Autokary Dalekobieżne (Polska)", City: "Cała Polska (Autokary)",
			Kind: "coach", URL: "https://gtfs.gis.flix.tech/gtfs_generic_eu.zip",
			ClipToBBox: true, BBox: BBox{13.0, 48.5, 24.8, 55.2},
		},
		{
			ID: "pks_rzeszow", Name: "PKS w Rzeszowie S.A.", City: "Podkarpacie (PKS Rzeszów)",
			Kind: "coach", URL: "https://www.mpkrzeszow.pl/gtfs-pks/latest.zip",
			BBox: BBox{21.2, 49.5, 23.0, 50.6},
		},
		{
			ID: "pks_kalisz", Name: "PKS Kalisz", City: "Wielkopolska (PKS Kalisz)",
			Kind: "coach", URL: "https://pks.kalisz.pl/wp-content/uploads/2024/10/PKS_20240927.zip",
			BBox: BBox{17.5, 51.4, 18.8, 52.1},
		},
		{
			ID: "lodz_suburban", Name: "Autobusy Podmiejskie i Regionalne (Łódzkie)", City: "Woj. Łódzkie (Regionalne)",
			Kind: "coach", URL: "https://raw.githubusercontent.com/qbx-tt/gtfs-lodz-suburban/main/gtfs-lodz-suburban.zip",
			BBox: BBox{18.7, 51.2, 20.4, 52.3},
		},
		{
			ID: "zyrardow", Name: "Żyrardowskie Przewozy Autobusowe", City: "Żyrardów / Mazowsze",
			Kind: "coach", URL: "https://github.com/minkowskimaciej/zyrardow/raw/main/zyrardow.zip",
			BBox: BBox{20.1, 51.8, 20.8, 52.3},
		},

		// ---- POMORZE & TRÓJMIASTO ----
		{
			ID: "gdansk", Name: "ZTM Gdańsk", City: "Gdańsk",
			Kind: "urban", URL: "https://ckan.multimediagdansk.pl/dataset/c24aa637-3619-4dc2-a171-a23eec8f2172/resource/30e783e4-2bec-4a7d-bb22-ee3e3b26ca96/download/gtfsgoogle.zip",
			HasGPS: true, BBox: BBox{18.30, 54.20, 19.00, 54.52},
		},
		{
			ID: "gdynia", Name: "ZKM Gdynia (Gdynia, Sopot, Rumia, Reda, Żukowo)", City: "Gdynia / Sopot / Okolice",
			Kind: "urban", URL: "https://api.zdiz.gdynia.pl/pt/gdynia-gtfs.zip",
			HasGPS: true, BBox: BBox{18.18, 54.32, 18.62, 54.65},
		},
		{
			ID: "wejherowo", Name: "MZK Wejherowo / Małe Trójmiasto", City: "Wejherowo / Reda / Rumia",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/wejherowo.zip",
			BBox: BBox{18.08, 54.52, 18.52, 54.68},
		},
		{
			ID: "tczew", Name: "MZK Tczew", City: "Tczew",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/tczew/gtfs/default",
			BBox: BBox{18.68, 54.02, 18.88, 54.15},
		},
		{
			ID: "slupsk", Name: "MZK Słupsk", City: "Słupsk",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/slupsk/gtfs/default",
			BBox: BBox{16.80, 54.38, 17.20, 54.62},
		},
		{
			ID: "elblag", Name: "ZKM Elbląg", City: "Elbląg",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/elblag.zip",
			BBox: BBox{19.25, 54.08, 19.58, 54.26},
		},

		// ---- DUŻE METROPOLIE POLSKI ----
		{
			ID: "warsaw", Name: "WTP / ZTM Warszawa", City: "Warszawa",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/warsaw.zip",
			BBox: BBox{20.45, 51.90, 21.48, 52.50},
		},
		{
			ID: "krakow_t", Name: "ZTP Kraków (Tramwaje)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_T.zip",
			HasGPS: true, BBox: BBox{19.75, 49.95, 20.22, 50.15},
		},
		{
			ID: "krakow_a", Name: "ZTP Kraków (Autobusy MPK)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_A.zip",
			HasGPS: true, BBox: BBox{19.55, 49.85, 20.38, 50.25},
		},
		{
			ID: "krakow_m", Name: "ZTP Kraków (Mobilis)", City: "Kraków",
			Kind: "urban", URL: "https://gtfs.ztp.krakow.pl/GTFS_KRK_M.zip",
			HasGPS: true, BBox: BBox{19.55, 49.85, 20.38, 50.25},
		},
		{
			ID: "poznan", Name: "ZTM Poznań", City: "Poznań",
			Kind: "urban", URL: "https://www.ztm.poznan.pl/pl/dla-deweloperow/getGTFSFile",
			HasGPS: true, BBox: BBox{16.45, 52.14, 17.30, 52.60},
		},
		{
			ID: "wroclaw", Name: "MPK Wrocław", City: "Wrocław",
			Kind: "urban", URL: "https://github.com/gtfs-proxies/02-MPK-Wroclaw/releases/latest/download/02-MPK-Wroclaw.zip",
			BBox: BBox{16.68, 50.96, 17.30, 51.28},
		},
		{
			ID: "lodz", Name: "MPK Łódź", City: "Łódź",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/lodz/gtfs/default",
			BBox: BBox{19.22, 51.62, 19.72, 51.92},
		},
		{
			ID: "gzm", Name: "ZTM Metropolia GZM (Śląsk i Zagłębie)", City: "Katowice / GZM",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/gzm.zip",
			BBox: BBox{18.45, 50.00, 19.55, 50.55},
		},
		{
			ID: "szczecin", Name: "ZDiTM Szczecin", City: "Szczecin",
			Kind: "urban", URL: "https://www.zditm.szczecin.pl/storage/gtfs/gtfs.zip",
			HasGPS: true, BBox: BBox{14.30, 53.28, 14.85, 53.60},
		},

		// ---- MIASTA WOJEWÓDZKIE I REGIONALNE W CAŁEJ POLSCE ----
		{
			ID: "bydgoszcz", Name: "ZDMiKP Bydgoszcz", City: "Bydgoszcz",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/bydgoszcz.zip",
			BBox: BBox{17.78, 52.96, 18.28, 53.26},
		},
		{
			ID: "torun", Name: "MZK Toruń", City: "Toruń",
			Kind: "urban", URL: "https://gtfs.um.torun.pl/gtfs/schedule.zip",
			HasGPS: true, BBox: BBox{18.46, 52.92, 18.92, 53.14},
		},
		{
			ID: "lublin", Name: "ZTM Lublin", City: "Lublin",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/lublin.zip",
			BBox: BBox{22.35, 51.09, 22.80, 51.40},
		},
		{
			ID: "rzeszow", Name: "ZTM Rzeszów", City: "Rzeszów",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/rzeszow.zip",
			BBox: BBox{21.82, 49.94, 22.18, 50.14},
		},
		{
			ID: "bialystok", Name: "BKM Białystok", City: "Białystok",
			Kind: "urban", URL: "http://komunikacja.bialystok.pl/cms/File/download/gtfs/google_transit.zip",
			BBox: BBox{22.95, 52.92, 23.35, 53.25},
		},
		{
			ID: "olsztyn", Name: "ZDZiT Olsztyn", City: "Olsztyn",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/olsztyn/gtfs/default",
			BBox: BBox{20.30, 53.68, 20.66, 53.88},
		},
		{
			ID: "opole", Name: "MZK Opole", City: "Opole",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/opole/gtfs/default",
			BBox: BBox{17.75, 50.56, 18.12, 50.78},
		},
		{
			ID: "kielce", Name: "ZTM Kielce", City: "Kielce",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/kielce.zip",
			BBox: BBox{20.42, 50.74, 20.84, 51.00},
		},
		{
			ID: "radom", Name: "MZDiK Radom", City: "Radom",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/radom.zip",
			BBox: BBox{21.00, 51.30, 21.34, 51.48},
		},
		{
			ID: "gorzow", Name: "MZK Gorzów Wlkp.", City: "Gorzów Wielkopolski",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/gorzow_wlkp.zip",
			BBox: BBox{15.05, 52.65, 15.42, 52.82},
		},
		{
			ID: "koszalin", Name: "MZK Koszalin", City: "Koszalin",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/koszalin/gtfs/default",
			BBox: BBox{16.00, 54.10, 16.36, 54.30},
		},
		{
			ID: "czestochowa", Name: "MPK Częstochowa", City: "Częstochowa",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/czestochowa/gtfs/default",
			BBox: BBox{18.95, 50.70, 19.32, 50.92},
		},
		{
			ID: "rybnik", Name: "KM Rybnik", City: "Rybnik",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/rybnik/gtfs/default",
			BBox: BBox{18.28, 50.00, 18.72, 50.22},
		},
		{
			ID: "plock", Name: "KM Płock", City: "Płock",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/plock/gtfs/default",
			BBox: BBox{19.54, 52.46, 19.90, 52.64},
		},
		{
			ID: "tarnow", Name: "MPK Tarnów", City: "Tarnów",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/tarnow/gtfs/default",
			BBox: BBox{20.84, 49.94, 21.14, 50.12},
		},
		{
			ID: "kalisz", Name: "KLA Kalisz", City: "Kalisz",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/kalisz/gtfs/default",
			BBox: BBox{17.92, 51.68, 18.24, 51.84},
		},
		{
			ID: "legnica", Name: "MPK Legnica", City: "Legnica",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/legnica/gtfs/default",
			HasGPS: true, BBox: BBox{16.05, 51.14, 16.30, 51.28},
		},
		{
			ID: "walbrzych", Name: "ZDKiUM Wałbrzych", City: "Wałbrzych",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/walbrzych/gtfs/default",
			BBox: BBox{16.16, 50.68, 16.44, 50.86},
		},
		{
			ID: "wloclawek", Name: "MPK Włocławek", City: "Włocławek",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/wloclawek/gtfs/default",
			BBox: BBox{18.96, 52.58, 19.22, 52.72},
		},
		{
			ID: "pila", Name: "MZK Piła", City: "Piła",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/pila/gtfs/default",
			BBox: BBox{16.64, 53.08, 16.86, 53.22},
		},
		{
			ID: "konin", Name: "MZK Konin", City: "Konin",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/konin/gtfs/default",
			BBox: BBox{18.14, 52.16, 18.40, 52.34},
		},
		{
			ID: "siedlce", Name: "MPK Siedlce", City: "Siedlce",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/siedlce/gtfs/default",
			BBox: BBox{22.18, 52.10, 22.38, 52.24},
		},
		{
			ID: "suwalki", Name: "PGK Suwałki", City: "Suwałki",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/suwalki/gtfs/default",
			BBox: BBox{22.84, 54.04, 23.04, 54.18},
		},
		{
			ID: "chelm", Name: "CLA Chełm", City: "Chełm",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/chelm/gtfs/default",
			BBox: BBox{23.38, 51.08, 23.58, 51.20},
		},
		{
			ID: "leszno", Name: "MZK Leszno", City: "Leszno",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/leszno/gtfs/default",
			BBox: BBox{16.48, 51.78, 16.68, 51.90},
		},
		{
			ID: "ostroleka", Name: "MZK Ostrołęka", City: "Ostrołęka",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/ostroleka/gtfs/default",
			BBox: BBox{21.48, 53.02, 21.68, 53.14},
		},
		{
			ID: "krosno", Name: "MKS Krosno", City: "Krosno",
			Kind: "urban", URL: "https://mks.ekrosno.pl/GTFS-ST/GTFS.zip",
			BBox: BBox{21.58, 49.60, 21.88, 49.76},
		},
		{
			ID: "przemysl", Name: "MZK Przemyśl", City: "Przemyśl",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/przemysl/gtfs/default",
			BBox: BBox{22.64, 49.70, 22.88, 49.86},
		},
		{
			ID: "kutno", Name: "MZK Kutno", City: "Kutno",
			Kind: "urban", URL: "https://api.zbiorkom.live/api6-open/kutno/gtfs/default",
			BBox: BBox{19.26, 52.16, 19.48, 52.30},
		},
		{
			ID: "elk", Name: "MZK Ełk", City: "Ełk",
			Kind: "urban", URL: "https://mkuran.pl/gtfs/elk.zip",
			BBox: BBox{22.14, 53.72, 22.50, 53.95},
		},
	}
	for i := range raw {
		raw[i].MinLon = raw[i].BBox.MinLon
		raw[i].MinLat = raw[i].BBox.MinLat
		raw[i].MaxLon = raw[i].BBox.MaxLon
		raw[i].MaxLat = raw[i].BBox.MaxLat
	}
	return raw
}
