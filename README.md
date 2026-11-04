# TrackEngine

TrackEngine is a REST API that turns the XML [Irish Rail realtime API](http://api.irishrail.ie/realtime/) into clean JSON, with caching, validation and consistent errors.

## Running

```sh
go run ./cmd/trackengine
go test -race ./...
go build -o trackengine ./cmd/trackengine
```

Or with Docker:

```sh
docker run -p 3555:3555 <registry>/rjmurg/trackengine:latest
```

### Releases

Pushing a tag (e.g. `2.0.0`) runs the tests, then builds the image and pushes it to Zot. The image is tagged with the version, `major.minor`, the commit SHA and `latest`. It's signed with cosign, and its provenance and SBOM are attached. Check the signature with:

```sh
cosign verify --key deploy/cosign.pub --insecure-ignore-tlog <registry>/rjmurg/trackengine:<tag>
```

The workflow needs the `ZOT_REGISTRY`, `ZOT_USER`, `ZOT_PASSWORD`, `COSIGN_PRIVATE_KEY` and `COSIGN_PASSWORD` secrets.

Requires Go 1.27+.

### Configuration

| Variable                | Default | Description                                                                         |
| ----------------------- | ------- | ----------------------------------------------------------------------------------- |
| `PORT`                  | `3555`  | Port to listen on                                                                   |
| `RATE_LIMIT_PER_MINUTE` | `120`   | Requests per minute per IP. `0` disables rate limiting                              |
| `TRUST_PROXY`           | `false` | Number of proxies in front of TrackEngine (e.g. `1`), so rate limiting sees real IPs |
| `UPSTREAM_TIMEOUT_MS`   | `10000` | Timeout for calls to the Irish Rail API                                             |
| `BASE_PATH`             | `/trackengine` | Path the proxy mounts TrackEngine at, as Traefik forwards it unchanged. Also served at the root. Empty disables it |

## API

All endpoints are `GET`. `GET /` returns the [OpenAPI 3.1](https://spec.openapis.org/oas/v3.1.0) schema of the whole API. Paths are matched exactly, including case and trailing slashes.

Errors look like `{ "message": "Station not found", "status": 404 }`. Upstream failures, including responses from Irish Rail that aren't valid, return `502` (or `504` on timeout).

Times are Irish local time (`HH:MM`, or `HH:MM:SS` in train history). Dates are `YYYY-MM-DD`.

`:type` parameters accept `all`/`a`, `mainline`/`main`/`m`, `suburban`/`sub`/`s` and `dart`/`d`.

### Stations

| Endpoint                              | Description                                                                    |
| ------------------------------------- | ------------------------------------------------------------------------------ |
| `/stations`                           | All stations                                                                   |
| `/stations/type/:type`                | Stations of one type                                                           |
| `/stations/code/:code/:minutes?`      | Trains due at a station in the next 1–90 minutes (default 90)                   |
| `/stations/name/:name/:minutes?`      | Same, looked up by station name or alias (e.g. `Connolly`)                     |
| `/stations/filter/:text`              | Search stations by name. Returns `[]` when nothing matches                     |
| `/stations/info/:code`                | Station details, its types, and a summary of the next 90 minutes               |

A known station with nothing due returns `200` with `"trains": []`. An unknown station returns `404`.

```json
GET /stations/code/BRAY/30
{
  "station": {
    "stationName": "Bray",
    "stationCode": "BRAY",
    "trains": [
      {
        "trainCode": "E832",
        "trainDate": "2026-10-28",
        "origin": "Bray",
        "destination": "Malahide",
        "originTime": "16:25",
        "destinationTime": "17:40",
        "status": "No Information",
        "lastLocation": null,
        "dueIn": 7,
        "late": 0,
        "direction": "Northbound",
        "trainType": "DART",
        "locationType": "Origin",
        "expectedDeparture": "16:25",
        "scheduledDeparture": "16:25"
      }
    ]
  }
}
```

Arrival times are left out at a train's origin, and departure times at its destination.

### Trains

| Endpoint                              | Description                                                                    |
| ------------------------------------- | ------------------------------------------------------------------------------ |
| `/trains`                             | All trains currently on the network                                            |
| `/trains/id/:id`                      | One current train by code, e.g. `/trains/id/E260`                               |
| `/trains/type/:type`                  | Current trains of one type                                                     |
| `/trains/routes`                      | Current trains grouped by origin, destination and direction                    |
| `/trains/history/:id/:date/:type?`    | Every stop of a train on a date (`DD-MM-YYYY` or `YYYY-MM-DD`). `:type` is `all` (default, includes timing points) or `stops` |

```json
GET /trains/id/P709
{
  "train": {
    "trainCode": "P709",
    "trainDate": "2026-10-28",
    "direction": "Southbound",
    "currentStatus": "Running",
    "origin": "Dundalk",
    "destination": "Dublin Connolly",
    "originTime": "11:05",
    "late": 0,
    "currentMessage": "Departed Dundalk next stop Drogheda",
    "latitude": 53.3,
    "longitude": -6.2,
    "publicMessage": "P709\n11:05 - Dundalk to Dublin Connolly (0 mins late)\nDeparted Dundalk next stop Drogheda"
  }
}
```

`currentStatus` is `Running`, `Not running` (not yet departed) or `Terminated`:

- Running trains have `late` and `currentMessage`.
- Terminated trains have `late` and `destinationTime`.
- Fields that couldn't be parsed from Irish Rail's message are `null`.

In train history, each stop's `stopType` is `Past`, `Current`, `Next` or `Future`. `arrival`/`departure` and `autoArrival`/`autoDepart` only appear once the train has passed that stop.

### Other

| Endpoint          | Description                                                                         |
| ----------------- | ----------------------------------------------------------------------------------- |
| `/other/status`   | Measures Irish Rail API latency: `ok`, `slow` (over 1s), or `503` when it's down     |
| `/other/network`  | Station and train counts, and the average delay of running trains                   |
| `/`               | This API's OpenAPI schema                                                           |
| `/healthz`        | Liveness check that doesn't call Irish Rail and isn't rate limited                 |

## Caching

Responses from Irish Rail are cached in memory:

| Data                     | Cached for |
| ------------------------ | ---------- |
| Station lists            | 6 hours    |
| Station search           | 1 hour     |
| Live trains and boards   | 20 seconds |
| Train history            | 1 minute   |

Concurrent requests share one upstream call, and failures aren't cached.

Station lists and live trains are refreshed in the background every 20 seconds as needed, so requests don't wait on Irish Rail. Polling starts with the server and pauses after 5 minutes without a request for that data; the next request waits for fresh data and resumes it. If a refresh fails, the last good data is served for another minute before clients see the failure.
