package gateway

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func object(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func near(t *testing.T, what string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.01 {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestParseLive(t *testing.T) {
	l := ParseLive(object(t, `{
	 "common_list": [
	  {"id":"0x02","val":"50.0","unit":"F"}, {"id":"0x07","val":"69%"}, {"id":"3","val":"41.0","unit":"F"},
	  {"id":"0x03","val":"32.0","unit":"F"}, {"id":"5","val":"0.1 inHg"}, {"id":"0x0B","val":"10.00 mph"},
	  {"id":"0x0C","val":"10.0 knots"}, {"id":"0x15","val":"12.67 Klux"}, {"id":"0x0A","val":"213"}, {"id":"0x99","val":"7"}],
	 "piezoRain": [{"id":"srain_piezo","val":"1"},{"id":"0x0E","val":"0.10 in/Hr"},{"id":"0x13","val":"2.00 in","battery":"5"}],
	 "wh25": [{"intemp":"20.5","unit":"C","inhumi":"47%","abs":"1013.6 hPa","rel":"29.92 inHg"}],
	 "lightning": [{"distance":"14 km","date":"2026-03-21T20:45:37","timestamp":"03/21/2026 20:45:37","count":"3","battery":"4"}],
	 "ch_aisle": [{"channel":"3","name":"Freezer","battery":"1","temp":"0.0","unit":"F","humidity":"--%"}],
	 "ch_leak": [{"channel":"1","name":"","battery":"5","status":"Leaking"}],
	 "ch_lds": [{"channel":"2","unit":"mm","air":"735 mm","depth":"--.-","total_heat":"504"}],
	 "debug": [{"heap":"1"}],
	 "ch_future": [{"channel":"1","wow":"12"}]}`), Units{Temp: "F", Pressure: "inHg", Wind: "mph", Rain: "in", Light: "W/m2"})
	for k, want := range map[string]float64{
		"temp.outdoor": 10, "humidity.outdoor": 69, "feels_like": 5, "dewpoint": 0, "vpd": 0.3386,
		"wind.speed": 4.4704, "wind.gust": 5.144, "solar": 100, "wind.dir": 213, "piezo.raining": 1,
		"piezo.rate": 2.54, "piezo.year": 50.8, "temp.indoor": 20.5, "pressure.abs": 1013.6, "pressure.rel": 1013.21,
		"lightning.distance": 14, "lightning.count": 3, "th.ch3.temp": -17.78, "leak.ch1.status": 1, "depth.ch2.air": 735,
	} {
		got, ok := l.Values[k]
		if !ok {
			t.Errorf("%s is missing", k)
			continue
		}
		near(t, k, got, want)
	}
	for _, k := range []string{"th.ch3.humidity", "depth.ch2.depth"} {
		if v, ok := l.Values[k]; ok {
			t.Errorf("%s = %v, but the gateway had no reading", k, v)
		}
	}
	if l.Names["th.ch3"] != "Freezer" || l.LastStrike != "2026-03-21T20:45:37" {
		t.Errorf("names %v, last strike %q", l.Names, l.LastStrike)
	}
	unknown, _ := json.Marshal(l.Unknown)
	if !strings.Contains(string(unknown), "0x99") || !strings.Contains(string(unknown), "wow") {
		t.Errorf("unrecognized readings were dropped: %s", unknown)
	}
}

func TestParseSensors(t *testing.T) {
	list := []map[string]any{
		{"img": "wh31", "type": "6", "name": "CH1", "id": "5b", "batt": "0", "signal": "4", "rssi": "-60", "idst": "1"},
		{"img": "wh31", "type": "7", "name": "CH2", "id": "5c", "batt": "1", "signal": "4", "idst": "1"},
		{"img": "wh90", "type": "48", "name": "Array", "id": "5106", "batt": "1", "signal": "4", "idst": "1"},
		{"img": "wh41", "type": "22", "name": "PM", "id": "C4", "batt": "6", "signal": "4", "idst": "1"},
		{"img": "wh40", "type": "3", "name": "Rain", "id": "FFFFFFFF", "batt": "9", "signal": "0", "idst": "1"},
		{"img": "wh45", "type": "39", "name": "CO2", "id": "fffffffe", "batt": "9", "signal": "0"},
		{"img": "wh45", "type": "39", "name": "CO2", "id": "fffffffe", "batt": "9", "signal": "0"},
	}
	got := map[int]Sensor{}
	parsed := ParseSensors(list)
	for _, s := range parsed {
		got[s.Type] = s
	}
	if len(parsed) != 6 {
		t.Errorf("%d sensors, want the repeated one dropped", len(parsed))
	}
	for typ, want := range map[int]string{6: "ok", 7: "low", 48: "low", 22: "external", 3: "unknown", 39: "unknown"} {
		if got[typ].BatteryState != want {
			t.Errorf("type %d battery is %s, want %s", typ, got[typ].BatteryState, want)
		}
	}
	if got[3].Registered || !got[3].Enabled || got[39].Enabled || !got[6].Registered {
		t.Error("registered or enabled is wrong")
	}
}

func TestRedact(t *testing.T) {
	b, _ := json.Marshal(Redact(object(t, `{"wifi_pwd":"s3cret","APpwd":"s3cret","wu_key":"s3cret","wow_key":"","mqtt_password":"s3cret",
		"wu_id":"KNC1","list":[{"key":"s3cret"}],"stationpassword":"s3cret","ssid":"home"}`)))
	if s := string(b); strings.Contains(s, "s3cret") || !strings.Contains(s, "KNC1") || !strings.Contains(s, `"wow_key":""`) {
		t.Error(s)
	}
}

func TestParseHistory(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	in := "\ufeffTime,Outdoor Temperature(℉),Wind(mph),Daily Rain(in),CH2 Humidity(%),SoilMoisture CH11(%),Mystery\n" +
		"2026-07-04 12:00,68.0,10,0.10,55,31,9\n" +
		"\x00\x00\x00\n" +
		"2026-07-04 12:05,--.-,20,0.20,56,\n" +
		"not a time,1,1,1,1,1,1\n" +
		"2026-07-04 11:00,99,99,99,99,99,99\n"
	p, err := ParseHistory(strings.NewReader(in), loc, DefaultUnits)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(p["temp.outdoor"]); n != 1 {
		t.Fatalf("%d temperatures, want 1", n)
	}
	near(t, "temperature", p["temp.outdoor"][0].V, 20)
	if got, want := p["temp.outdoor"][0].T, time.Date(2026, 7, 4, 16, 0, 0, 0, time.UTC).Unix(); got != want {
		t.Errorf("time %d, want %d", got, want)
	}
	if len(p["wind.speed"]) != 2 || len(p["th.ch2.humidity"]) != 2 || len(p["soil.ch11.moisture"]) != 1 {
		t.Errorf("points: %v", p)
	}
	near(t, "rain", p["rain.day"][1].V, 5.08)
	if _, err := ParseHistory(strings.NewReader("<html>\n"), loc, DefaultUnits); err == nil {
		t.Error("a web page passed for a history file")
	}
}

func TestParseCard(t *testing.T) {
	c := ParseCard(object(t, `{"info":{"Name":"SC16G","Interval":"1"},"file_list":[{"name":"202412Allsensors_B.csv","type":"file","size":"1 KB"},
		{"name":"log","type":"dir"},{"name":"readme.txt","type":"1"}]}`))
	if c.Interval != time.Minute || len(c.Files) != 2 || c.Files[0].Month.Format("2006-01") != "2024-12" || !c.Files[1].Month.IsZero() {
		t.Errorf("%+v", c)
	}
}
