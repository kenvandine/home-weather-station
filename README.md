# Home Weather Station

A local dashboard and history for Ecowitt weather stations. It reads a GW3000
gateway over your home network, keeps every reading, and serves a web page
with current conditions, charts and past weather. Nothing goes to the cloud.

- **Now**: current conditions, with the last 24 hours drawn under a sky as
  bright as your light sensor measured it.
- **Charts**: click any reading to see it over time. Pick a range, or drag
  across the chart to zoom. The detail follows the range: hourly for days,
  then daily, weekly and monthly. Readings with the same unit can be compared.
- **History**: a table of days, weeks or months with highs, lows, rain and wind.
- **Station**: what the WS View Plus app shows. Every live value, sensor IDs,
  battery and signal, rain totals and gains, calibration, upload services,
  device and network details, and SD card files. It is read-only, and
  passwords and upload keys are hidden.

## Install

```sh
sudo snap install home-weather-station --edge
sudo snap set home-weather-station gateway=192.168.1.50   # your GW3000
```

Open `http://<this machine>:8099`. To check that a gateway answers:

```sh
home-weather-station check 192.168.1.50
```

Give the gateway a fixed address in your router, so it does not move.

### On your tailnet, with pokapod

```sh
pokapod deploy home-weather-station --channel latest/edge --port 8099 \
  --set gateway=192.168.1.50
```

The pod has to be able to reach the gateway's address on your local network.
The usual LXD bridge allows that. Links in the app are relative, so it needs no
`--set-base-url`.

There is no login. Anyone who can reach the port can see the weather and the
station's details, so do not expose it to the internet.

### As an app on your phone or computer

The page can be installed as an app, with its own icon and window. Browsers only
offer this over HTTPS, so open the tailnet address that pokapod gives you (or
`http://localhost:8099` on the machine itself).

- **Android, Chrome**: menu, then *Add to Home screen*, then *Install*.
- **iPhone and iPad, Safari**: Share, then *Add to Home Screen*.
- **Desktop Chrome or Edge**: the install button in the address bar.

It takes its name from `station-name`. Readings always come live from the
station, so away from your network and tailnet the app opens but shows no weather.

## Settings

Set these with `sudo snap set home-weather-station name=value`.

| Name | Default | Meaning |
|---|---|---|
| `gateway` | | Address of the gateway |
| `gateway-password` | | Only if the gateway's own web page asks for one |
| `port` | `8099` | Port to serve on |
| `listen` | all addresses | One address to serve on, such as `127.0.0.1` |
| `station-name` | `Home weather` | Title of the page |
| `timezone` | the gateway's | When days start, such as `America/New_York` |
| `poll-interval` | `15` | Seconds between live readings |
| `record-interval` | `60` | Seconds between saved readings |
| `raw-days` | `90` | Days to keep full detail; hourly summaries are kept forever |
| `import-sd` | `true` | Fill gaps from the gateway's SD card |

Readings live in `/var/snap/home-weather-station/common/weather.db`.

## How history works

Readings are saved once a minute and also summed up by the hour. Charts finer
than an hour use the saved readings, and everything longer uses the hourly
summaries. On first contact, and after any gap over ten minutes, the app copies
what it missed from the gateway's SD card. The first copy brings in the whole
card. Rainfall is worked out from the gauge's yearly counter, so rain that falls
while the app is off still counts.

## Develop

```sh
go test ./...
go run ./cmd/fake-gateway &       # pretends to be a GW3000 with 14 months of history
HWS_GATEWAY=127.0.0.1:8180 HWS_FILES_URL=http://127.0.0.1:8181 \
  go run ./cmd/home-weather-station serve
```

Every setting has a matching variable, such as `HWS_RECORD_INTERVAL`. Build the
snap with `snapcraft pack`.

Pushes to `main` publish to the `edge` channel once the snap name is registered
and the `SNAPCRAFT_STORE_CREDENTIALS` secret is set.

The Barlow typeface in `web/` is under the SIL Open Font License.
