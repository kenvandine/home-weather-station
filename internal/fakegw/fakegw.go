// Package fakegw imitates a GW3000 closely enough to develop and test against,
// with weather that is invented but hangs together.
package fakegw

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// Gateway answers like a GW3000 showing US units, with a WS90, a tipping
// gauge, and a spread of channel sensors.
type Gateway struct {
	Loc *time.Location
	// Since is when the SD card's history begins.
	Since time.Time
	Now   func() time.Time
	// Password, if set, must be sent to /set_login_info first.
	Password string
	loggedIn bool
}

// wave is smooth noise from -1 to 1 with roughly the given period in hours.
func wave(h, period, phase float64) float64 {
	a := 2 * math.Pi * h / period
	return (math.Sin(a+phase) + 0.6*math.Sin(a*1.618+phase*2.1) + 0.4*math.Sin(a*2.71+phase*3.7)) / 2
}

// reading is the invented weather at one moment, in metric units.
type reading struct {
	temp, hum, dew, feels, press, wind, gust, dir, solar, uv, rate float64
	indoor, indoorHum                                              float64
}

func (g *Gateway) at(t time.Time) reading {
	h := float64(t.Unix()) / 3600
	l := t.In(g.Loc)
	day := float64(l.YearDay())
	tod := float64(l.Hour()) + float64(l.Minute())/60 + float64(l.Second())/3600
	season := -math.Cos(2 * math.Pi * (day - 18) / 365)
	front := wave(h, 130, 0.4) // the weather systems passing through

	var r reading
	r.press = 1016 + 9*front + 0.8*math.Sin(2*math.Pi*tod/12)
	wet := math.Max(0, -front-0.35) * 2.2
	shower := math.Max(0, wave(h, 7, 1.3)-0.25)
	r.rate = math.Round(wet*shower*14*10) / 10
	cloud := math.Min(1, math.Max(0, 0.35-front*0.8+0.2*wave(h, 5, 2)))

	half := 6 + 1.9*season // half the day length, in hours
	if x := (tod - 12.6) / half; math.Abs(x) < 1 {
		up := math.Cos(x * math.Pi / 2)
		flicker := 1 - 0.75*cloud - 0.12*cloud*math.Abs(wave(h, 0.7, 0))
		r.solar = math.Round((620+330*season)*math.Pow(up, 1.25)*flicker*10) / 10
		r.uv = math.Round(math.Max(0, r.solar/105*up))
	}
	r.temp = 13.5 + 11*season + 4.5*wave(h, 170, 2.2) + (4.8-3*cloud)*math.Cos(2*math.Pi*(tod-15.2)/24) - 1.5*wet
	r.hum = math.Round(math.Min(99, math.Max(18, 62-14*math.Cos(2*math.Pi*(tod-15)/24)-13*front+18*wet)))
	r.dew = dewpoint(r.temp, r.hum)
	r.wind = math.Max(0, 2.1+2.4*math.Abs(wave(h, 40, 1))+1.3*math.Cos(2*math.Pi*(tod-15)/24)+0.9*wave(h, 0.4, 0)+1.4*wet)
	r.gust = r.wind*1.45 + 0.6 + math.Abs(wave(h, 0.23, 2))
	r.dir = math.Mod(235+70*wave(h, 90, 0.9)+18*wave(h, 1.1, 0)+360, 360)
	r.feels = r.temp
	if kmh := r.wind * 3.6; r.temp <= 10 && kmh > 4.8 {
		p := math.Pow(kmh, 0.16)
		r.feels = 13.12 + 0.6215*r.temp - 11.37*p + 0.3965*r.temp*p
	} else if r.temp > 26 {
		r.feels = r.temp + (r.hum-40)*0.06
	}
	r.indoor = 20.8 + 1.6*season + 0.5*math.Cos(2*math.Pi*(tod-19)/24)
	r.indoorHum = math.Round(44 + 7*season + 3*wave(h, 30, 0))
	return r
}

func dewpoint(t, h float64) float64 {
	x := math.Log(h/100) + 17.62*t/(243.12+t)
	return 243.12 * x / (17.62 - x)
}

// totals integrates the rain rate since each reset, in mm.
type totals struct{ day, week, month, year, event float64 }

const rainStep = 5 * time.Minute

func (t *totals) step(g *Gateway, at time.Time) {
	l := at.In(g.Loc)
	if l.Hour() == 0 && l.Minute() == 0 {
		t.day = 0
		if l.Weekday() == time.Sunday {
			t.week = 0
		}
		if l.Day() == 1 {
			t.month = 0
			if l.Month() == time.January {
				t.year = 0
			}
		}
	}
	add := g.at(at).rate * rainStep.Hours()
	t.day, t.week, t.month, t.year = t.day+add, t.week+add, t.month+add, t.year+add
	if add > 0 {
		t.event += add
	} else if g.at(at.Add(-12*time.Hour)).rate == 0 {
		t.event = 0
	}
}

func (g *Gateway) totals(now time.Time) totals {
	l := now.In(g.Loc)
	var t totals
	for at := time.Date(l.Year(), 1, 1, 0, 0, 0, 0, g.Loc); !at.After(now); at = at.Add(rainStep) {
		t.step(g, at)
	}
	return t
}

func f(c float64) string   { return fmt.Sprintf("%.1f", c*1.8+32) }
func in(mm float64) string { return fmt.Sprintf("%.2f", mm/25.4) }
func mph(v float64) string { return fmt.Sprintf("%.2f", v/0.44704) }
func hg(v float64) string  { return fmt.Sprintf("%.2f", v/33.86389) }

type obj = map[string]any

func rain(r reading, t totals) []obj {
	return []obj{
		{"id": "0x0D", "val": in(t.event) + " in"}, {"id": "0x0E", "val": in(r.rate) + " in/Hr"},
		{"id": "0x7C", "val": in(t.day) + " in"}, {"id": "0x10", "val": in(t.day) + " in"},
		{"id": "0x11", "val": in(t.week) + " in"}, {"id": "0x12", "val": in(t.month) + " in"},
		{"id": "0x13", "val": in(t.year) + " in", "battery": "5"},
	}
}

func (g *Gateway) live() obj {
	now := g.Now()
	r, t := g.at(now), g.totals(now)
	h := float64(now.Unix()) / 3600
	raining := "0"
	if r.rate > 0 {
		raining = "1"
	}
	piezo := append([]obj{{"id": "srain_piezo", "val": raining}}, rain(r, t)...)
	return obj{
		"common_list": []obj{
			{"id": "0x02", "val": f(r.temp), "unit": "F"}, {"id": "0x07", "val": fmt.Sprintf("%.0f%%", r.hum)},
			{"id": "3", "val": f(r.feels), "unit": "F"}, {"id": "4", "val": f(r.feels - 0.6), "unit": "F"},
			{"id": "5", "val": "0.112 inHg"}, {"id": "0x03", "val": f(r.dew), "unit": "F"},
			{"id": "0x0B", "val": mph(r.wind) + " mph"}, {"id": "0x0C", "val": mph(r.gust) + " mph"},
			{"id": "0x19", "val": mph(r.gust*1.3) + " mph"}, {"id": "0x15", "val": fmt.Sprintf("%.2f W/m2", r.solar)},
			{"id": "0x17", "val": fmt.Sprintf("%.0f", r.uv)}, {"id": "0x0A", "val": fmt.Sprintf("%.0f", r.dir)},
			{"id": "0x6D", "val": fmt.Sprintf("%.0f", g.at(now.Add(-5*time.Minute)).dir)},
		},
		"piezoRain": piezo,
		"rain":      rain(r, t)[:7],
		"wh25": []obj{{"intemp": f(r.indoor), "unit": "F", "inhumi": fmt.Sprintf("%.0f%%", r.indoorHum),
			"abs": hg(r.press-9) + " inHg", "rel": hg(r.press) + " inHg"}},
		"lightning": []obj{{"distance": "8.7 mi", "date": now.Add(-50 * time.Hour).In(g.Loc).Format("2006-01-02T15:04:05"),
			"timestamp": now.Add(-50 * time.Hour).In(g.Loc).Format("01/02/2006 15:04:05"), "count": "0", "battery": "4"}},
		"ch_pm25": []obj{{"channel": "1", "PM25": fmt.Sprintf("%.1f", 7+4*wave(h, 20, 0)), "PM25_RealAQI": "32",
			"PM25_24HAQI": "35", "battery": "6"}},
		"ch_aisle": []obj{
			{"channel": "1", "name": "Greenhouse", "battery": "0", "temp": f(r.temp + 4 + r.solar/90), "unit": "F", "humidity": "71%"},
			{"channel": "2", "name": "Garage", "battery": "0", "temp": f(r.temp*0.6 + 6), "unit": "F", "humidity": "55%"},
			{"channel": "3", "name": "Freezer", "battery": "1", "temp": f(-18 + wave(h, 2, 0)), "unit": "F", "humidity": "--%"},
		},
		"ch_soil": []obj{
			{"channel": "1", "name": "Raised bed", "battery": "4", "voltage": "1.50", "humidity": fmt.Sprintf("%.0f%%", 41+9*wave(h, 160, 3))},
			{"channel": "2", "name": "", "battery": "1", "voltage": "1.10", "humidity": fmt.Sprintf("%.0f%%", 33+6*wave(h, 190, 1))},
		},
		"ch_leak": []obj{{"channel": "1", "name": "Water heater", "battery": "5", "status": "Normal"}},
		"ch_temp": []obj{{"channel": "1", "name": "Pond", "battery": "3", "voltage": "1.54", "temp": f(9 + r.temp*0.3), "unit": "F"}},
		"debug":   []obj{{"heap": "114512", "runtime": "1009602", "usr_interval": "60", "is_cnip": false}},
	}
}

func sensors() []obj {
	list := []obj{
		{"img": "wh69", "type": "0", "name": "Temp & Humidity & Solar & Wind & Rain", "id": "FFFFFFFF", "batt": "9", "rssi": "--", "signal": "0", "idst": "1"},
		{"img": "wh40", "type": "3", "name": "Rain", "id": "C3D1", "batt": "5", "rssi": "-71", "signal": "4", "idst": "1"},
		{"img": "wh25", "type": "4", "name": "Temp & Humidity & Pressure", "id": "E7", "batt": "0", "rssi": "-48", "signal": "4", "idst": "1"},
	}
	th := []string{"5B", "BE", "D0"}
	for i := 1; i <= 8; i++ {
		s := obj{"img": "wh31", "type": fmt.Sprint(5 + i), "name": fmt.Sprintf("Temp & Humidity CH%d", i), "id": "FFFFFFFF", "batt": "9", "rssi": "--", "signal": "0", "idst": "1"}
		if i <= len(th) {
			s["id"], s["signal"], s["rssi"], s["batt"] = th[i-1], fmt.Sprint(5-i), fmt.Sprint(-60-7*i), map[bool]string{true: "1", false: "0"}[i == 3]
		}
		list = append(list, s)
	}
	return append(list,
		obj{"img": "wh51", "type": "14", "name": "Soil moisture CH1", "id": "CD19", "batt": "4", "rssi": "-77", "signal": "4", "idst": "1"},
		obj{"img": "wh51", "type": "15", "name": "Soil moisture CH2", "id": "BA23", "batt": "1", "rssi": "-92", "signal": "2", "idst": "1"},
		obj{"img": "wh41", "type": "22", "name": "PM2.5 CH1", "id": "C497", "batt": "6", "rssi": "-66", "signal": "4", "idst": "1"},
		obj{"img": "wh57", "type": "26", "name": "Lightning", "id": "D03C", "batt": "4", "rssi": "-74", "signal": "4", "idst": "1"},
		obj{"img": "wh55", "type": "27", "name": "Leak CH1", "id": "D27E", "batt": "5", "rssi": "-69", "signal": "4", "idst": "1"},
		obj{"img": "wh34", "type": "31", "name": "Temp CH1", "id": "2AE7", "batt": "3", "rssi": "-81", "signal": "3", "idst": "1"},
		obj{"img": "wh45", "type": "39", "name": "PM25 & PM10 & CO2", "id": "FFFFFFFE", "batt": "9", "rssi": "--", "signal": "0", "idst": "0"},
		obj{"img": "wh90", "type": "48", "name": "Temp & Humidity & Solar & Wind & Rain", "id": "5106", "batt": "5", "rssi": "-63", "signal": "4", "idst": "1", "version": "157"},
	)
}

func (g *Gateway) card() obj {
	files := []obj{}
	now := g.Now()
	s := g.Since.In(g.Loc)
	for m := time.Date(s.Year(), s.Month(), 1, 0, 0, 0, 0, g.Loc); !m.After(now); m = m.AddDate(0, 1, 0) {
		p := m.Format("200601")
		files = append(files, obj{"name": p + "A.csv", "type": "file", "size": "1012 KB"},
			obj{"name": p + "Allsensors_A.csv", "type": "file", "size": "1433 KB"})
	}
	return obj{"info": obj{"Name": "SC16G", "Type": "SDHC/SDXC", "Speed": "20 MHz", "Size": "15193 MB", "Interval": "5"},
		"file_list": files}
}

// ServeHTTP answers the JSON API.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	page := strings.TrimPrefix(r.URL.Path, "/")
	if page == "set_login_info" {
		g.loggedIn = true
		return
	}
	if g.Password != "" && !g.loggedIn {
		fmt.Fprint(w, "<html>login</html>")
		return
	}
	now := g.Now()
	var v any
	switch page {
	case "get_livedata_info":
		v = g.live()
	case "get_units_info":
		v = obj{"temperature": "1", "pressure": "1", "wind": "2", "rain": "1", "light": "1"}
	case "get_version":
		v = obj{"version": "Version: GW3000B_V1.0.9", "newVersion": "0", "platform": "ecowitt"}
	case "get_sensors_info":
		all := sensors()
		switch r.FormValue("page") {
		case "1":
			v = all[:11]
		case "2":
			v = all[11:]
		default:
			v = []obj{}
		}
	case "get_device_info":
		v = obj{"sensorType": "1", "rf_freq": "2", "AFC": "0", "tz_auto": "1", "tz_name": g.Loc.String(), "tz_index": "39",
			"dst_stat": "1", "radcompensation": "0", "date": now.In(g.Loc).Format("2006-01-02T15:04"), "upgrade": "0",
			"apAuto": "1", "newVersion": "0", "curr_msg": "", "apName": "GW3000B-WIFIEXMP", "APpwd": "not-a-real-password", "time": "20"}
	case "get_network_info":
		v = obj{"mac": "02:00:00:00:00:01", "ethIpType": "1", "ethIP": "192.0.2.50", "ethMask": "255.255.255.0", "ethGateway": "192.0.2.1",
			"ethDNS": "192.0.2.1", "ssid": "example", "wifi_pwd": "bm90LXJlYWw=", "wifi_DNS": "", "staIpType": "1",
			"wifi_ip": "0.0.0.0", "wifi_mask": "0.0.0.0", "wifi_gateway": "0.0.0.0"}
	case "get_ws_settings":
		v = obj{"platform": "ecowitt", "ost_interval": "1", "sta_mac": "02:00:00:00:00:01", "wu_interval": "5", "wu_id": "KEXAMPLE1",
			"wu_key": "not-a-real-key", "wcl_interval": "0", "wcl_id": "", "wcl_key": "", "wow_interval": "0", "wow_id": "", "wow_key": "",
			"Customized": "disable", "Protocol": "ecowitt", "ecowitt_ip": "", "ecowitt_path": "/data/report/", "ecowitt_port": "80",
			"ecowitt_upload": "60", "mqtt_host": "", "mqtt_port": "0", "mqtt_topic": "ecowitt/020000000001", "mqtt_password": ""}
	case "get_rain_totals":
		t := g.totals(now)
		v = obj{"rainFallPriority": "2", "list": []obj{{"gauge": "No rain gauge", "value": "0"},
			{"gauge": "Traditional rain gauge", "value": "1"}, {"gauge": "Piezoelectric rain gauge", "value": "2"}},
			"rainDay": in(t.day), "rainWeek": in(t.week), "rainMonth": in(t.month), "rainYear": in(t.year), "rainGain": "1.00",
			"rstRainDay": "0", "rstRainWeek": "0", "rstRainYear": "0", "piezo": "1"}
	case "get_piezo_rain":
		t := g.totals(now)
		v = obj{"drain_piezo": in(t.day), "wrain_piezo": in(t.week), "mrain_piezo": in(t.month), "yrain_piezo": in(t.year),
			"rain1_gain": "1.00", "rain2_gain": "1.00", "rain3_gain": "1.00", "rain4_gain": "1.00", "rain5_gain": "1.00"}
	case "get_calibration_data":
		v = obj{"SolarRadWave": "126.7", "solarRadGain": "1.00", "uvGain": "1.00", "windGain": "1.00", "inTempOffset": "0.0",
			"inHumiOffset": "0", "absOffset": "0.00", "relOffset": "0.27", "outTempOffset": "0.0", "outHumiOffset": "0",
			"windDirOffset": "0", "th_cli": true, "wh34_cli": true, "pm25_cli": true, "soil_cli": true}
	case "get_cli_soilad":
		v = []obj{{"id": "0xCD19", "ch": "1", "name": "Raised bed", "soilVal": "41", "nowAd": "214", "minVal": "70", "maxVal": "450", "checked": false},
			{"id": "0xBA23", "ch": "2", "name": "", "soilVal": "33", "nowAd": "186", "minVal": "70", "maxVal": "450", "checked": false}}
	case "get_cli_multiCh":
		v = []obj{{"id": "0x5B", "name": "Greenhouse", "channel": "1", "temp": "0.0", "humi": "0"},
			{"id": "0xBE", "name": "Garage", "channel": "2", "temp": "-0.4", "humi": "2"}}
	case "get_cli_wh34":
		v = []obj{{"id": "0x2AE7", "name": "Pond", "channel": "1", "temp": "0.0"}}
	case "get_cli_pm25":
		v = []obj{{"id": "0xC497", "name": "", "channel": "1", "val": "0.0"}}
	case "get_sdmmc_info":
		v = g.card()
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// Files serves the SD card's history, as the gateway does on port 81.
func (g *Gateway) Files() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if len(name) < 11 || !strings.HasSuffix(name, "A.csv") {
			http.NotFound(w, r)
			return
		}
		from, err := time.ParseInLocation("200601", name[:6], g.Loc)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		all := strings.Contains(name, "Allsensors")
		if all {
			fmt.Fprint(w, "Time,CH1 Temperature(℉),CH1 Humidity(%),CH2 Temperature(℉),CH2 Humidity(%),SoilMoisture CH1(%),SoilMoisture CH2(%),WN34 CH1(℉),PM2.5 CH1(ug/m3)\n")
		} else {
			fmt.Fprint(w, "Time,Indoor Temperature(℉),Indoor Humidity(%),Outdoor Temperature(℉),Outdoor Humidity(%),Dew Point(℉),Feels Like(℉),Wind(mph),Gust(mph),Wind Direction(deg),ABS Pressure(inHg),REL Pressure(inHg),Solar Rad(w/m2),UV-Index,Piezo Rate(in/hr),Piezo Daily Rain(in),Piezo Weekly Rain(in),Piezo Monthly Rain(in),Piezo Yearly Rain(in),Thunder count,Thunder distance(mi)\n")
		}
		t := g.totals(from.Add(-time.Second))
		now := g.Now()
		for at := from; at.Before(from.AddDate(0, 1, 0)) && at.Before(now); at = at.Add(rainStep) {
			t.step(g, at)
			if at.Before(g.Since) {
				continue
			}
			x := g.at(at)
			h := float64(at.Unix()) / 3600
			stamp := at.In(g.Loc).Format("2006-01-02 15:04")
			if all {
				fmt.Fprintf(w, "%s,%s,71,%s,55,%.0f,%.0f,%s,%.1f\n", stamp, f(x.temp+4+x.solar/90), f(x.temp*0.6+6),
					41+9*wave(h, 160, 3), 33+6*wave(h, 190, 1), f(9+x.temp*0.3), 7+4*wave(h, 20, 0))
				continue
			}
			strikes := 0
			if l := at.In(g.Loc); x.rate > 9 && l.Month() > 4 && l.Month() < 10 {
				strikes = int(x.rate)
			}
			fmt.Fprintf(w, "%s,%s,%.0f,%s,%.0f,%s,%s,%s,%s,%.0f,%s,%s,%.2f,%.0f,%s,%s,%s,%s,%s,%d,--\n", stamp,
				f(x.indoor), x.indoorHum, f(x.temp), x.hum, f(x.dew), f(x.feels), mph(x.wind), mph(x.gust), x.dir,
				hg(x.press-9), hg(x.press), x.solar, x.uv, in(x.rate), in(t.day), in(t.week), in(t.month), in(t.year), strikes)
		}
	})
}
