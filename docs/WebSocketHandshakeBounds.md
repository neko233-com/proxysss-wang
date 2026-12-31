# WebSocket handshake allocation bounds

The existing strict, fixed-origin HTTP/1.1 WebSocket handshake grammar is unchanged for admitted requests and responses. Before materializing header lines, the parser scans the bounded header bytes for complete CRLF pairs and at most 100 breaks (one start line, at most 100 fields). Bare CR/LF or invalid control bytes are refused; the terminating CRLFCRLF and subsequent opaque data are separate. Header names use only the first colon, capped by the existing 128-byte token rule. Remaining colons in field values are preserved byte-for-byte in forwarded opaque lines. Existing request start-line and Connection/subprotocol commas are counted before splitting, preserving the existing two-space/2-part/16-part grammar.

Direct Response subprotocol selection still compares exact offered tokens after trimming ASCII spaces/tabs, without splitting the supplied offer or creating per-token substrings. This is a membership check, not a new validator for direct callers; a preceding non-ASCII token and a direct list longer than 16 still allow selection of an exact ASCII token. The wire Request path retains its 16-protocol admission cap. No added transport policy, authority semantics, changed extension handling, or new network implementation.

## Actual scoped acceptance

Official released Wang 1.1.0 Linux x86_64 executable SHA256 `63412b8b59ceaf38681620231b38f37ca93f5346ed38fa10aa49f06042dce6fc`, CWANG=0, empty PATH, one test worker, private exact-source harness. Strict ownership check test 75 functions/4 modules/0 diagnostics, plain entry 163/9/0, WSS entry 271/14/0. Two new tests passed each in Source, WBC and native (6/6, no failed/skipped/unsupported). The 9-module native plain WS binary (plugins off, 704521 bytes, SHA256 `610b757dea11a64506103ec57f430577e82df1965251eef0a9859388bb2afe82`) passed one independent loopback smoke:

- Three malformed requests returned 400 before any origin request (field count, bare LF, 17 offered protocols).
- 512 colons in a one-field opaque value were preserved exactly in both directions; 16th offered protocol selected.
- A 101-field origin response returned 502; exact two origin requests total.

All eight commands exited 0 with empty stderr; owned test scratch deleted. No historical suite rerun. WSS was strict source checked only, no actual TLS session. No allocation count, RSS, throughput, other target, installed package, Kiri or toolchain/sidecar migration claim.

Reproduce affected cases only with `tests/WebSocketBoundedFields.test.wang` and `scripts/WebSocketBoundedFieldsSmoke.py <native-plain-binary>` in an isolated owned loopback test environment.
