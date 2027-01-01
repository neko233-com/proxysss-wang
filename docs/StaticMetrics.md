# Optional static aggregate metrics

The ordinary native static entrypoint accepts `--metrics`, default off. This emits fixed-field JSON records on local stderr; no public HTTP metrics endpoint, path, request header, host, URI, ID or request-derived label.

```sh
CWANG=0 wang build-bin src/MainStatic.wang --backend native --no-plugins -o build/static
/path/to/build/static/proxysss-wang 127.0.0.1:0 asset.bin --metrics --drain-file stop.marker
```

Use a trusted working directory and the existing numeric loopback listener / operator drain-marker policy. With no flag, the previous default remains quiet except its existing operational messages. With `--observe` alone, prior readiness and per-request outcomes remain unchanged. Both flags can coexist. `--check-config` reports `metrics:true` only when explicitly requested; duplicate or unknown options remain errors. No implicit network action in check-config.

## Record contract

Each record has exactly the following keys: `kind` ("static_metrics"), `final` (boolean), `accepted`, `retired`, `completed`, `interrupted`, `status_none`, `status_2xx`, `status_3xx`, `status_4xx`, `status_5xx`, `status_other`, `body_bytes_accepted`, `active`, and `capacity` (4). All other values are integer counters or gauges.

- `accepted`: accepted socket entering the existing slot (not TCP backlog).
- `retired`: a locally retired accepted socket, counted once by the existing close path. `completed` means exactly the existing outcome reason "completed", including fully handled error responses; other reasons increment `interrupted`. This is not peer delivery or application success.
- Status classes describe the selected HTTP status at retirement, including an interrupted send; none means no status selected. They are not proof a peer received a header.
- `body_bytes_accepted`: sum of existing accepted body-byte counts at retirement, including partial progress; HEAD has zero body bytes. Active in-flight body progress is not yet included. This is not proof of delivered bytes.
- `active` uses the existing active-slot count, with no extra scan. Cumulative counters independently saturate at signed64 max (9,223,372,036,854,775,807), never wrap; after saturation sums of categories may no longer equal other totals. Consumers needing exact 64-bit precision should parse JSON numbers accordingly.
- First eligible sample is immediate, then at least 1,000ms apart on the existing event clock; backward clock movement suppresses periodic emission until the next eligible tick. One final zero-active sample is forced on marker drain completion (including forced drain), even inside the periodic interval. No OS-signal exit guarantee. Synchronous local stderr must be drained by the operator; no throughput/RSS measurement.

## Scoped actual qualification

Official Wang1.1.0 Linux x86_64 CWANG=0 compiler SHA256 `63412b8b59ceaf38681620231b38f37ca93f5346ed38fa10aa49f06042dce6fc`, immutable source candidate `7fe22c491c87a5dab40a5e0a2df8201f49bcf888`, free native [run 53158165341](https://github.com/neko233-com/proxysss-wang/actions/runs/53158165341), first attempt strict ownership exit0; exactly three selected pure tests each on Source and WBC (6/6, zero failed/skipped/unsupported). Tests cover status categories/retirement/JSON, periodic/final and backward/signed64 clock edge, and independent counter saturation. Actual native operator SHA256 `a75cc0554e59b0eaabe06f25f4d4c34a9032f3652f0855b50d9e32d8427b4863` (794,341 bytes).

The actual fixture ran four fresh, ephemeral, owned 127.0.0.1 listeners (default, observe, both, metrics-only). Check-config default retained its prior fields and enabled mode added only metrics:true, duplicate refused. Default runtime emitted no JSON records, old observe shape and drain messages remained exact, both flags coexisted. Metrics-only used a six-byte GET, HEAD, 404 and one incomplete-header connection canceled by the existing marker drain; a live sample recorded active1/accepted4/retired3 before final active0, accepted4, retired4, completed3, interrupted1, selected2xx2/4xx1/no status1, body bytes accepted6. Fixed record fields, no raw fixture label or path, no per-request records in metrics-only; final exactly once. All outer witness command stderr empty (operator stderr captured and checked by the fixture), independent native fixture exit0 and owned cleanup. No external target/traffic, public listener, sustained load, physical pressure, performance/RSS, native pure-test mode, other target, installed module or toolchain migration claim.
