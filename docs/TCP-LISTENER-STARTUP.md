# Checked TCP gateway startup (2026-12-29)

Core pin [`db54b244a3ec1cf53360ab780efcaabb8f49f0c9`](https://github.com/neko233-com/wang-mig/commit/db54b244a3ec1cf53360ab780efcaabb8f49f0c9), source-built Wang1.0.10 compiler SHA256 `0d4bbd461055d6e069d08915cce0cc999e1b9d97ef7961cce4e590c8cb2bbc97`. Existing fixed loopback route parsing/normalization remains unchanged. All TCP entrypoints use checked `Net.TryTcpListen` rather than legacy trapping `Net.TcpListen`; occupied bind returns exit2 with bounded full error `AddressInUse`, no raw endpoint, credential path or trap. Preflight `--check-config` remains structural (no bind). Any acquired TLS client/server config is explicitly closed before exit; H2 RunWith returns status to its caller, so dual-TLS caller shuts down provider before exit2, normal drain remains exit0. H3 uses UDP and is not modified. No arbitrary public bind, retry, fallback or open proxy.

## Actual Mac arm64 (five modes)

Frozen compiler native `--backend native --no-plugins`, checked all affected **ten** modes (source checker and ownership). Independent `TcpListenerStartupSmoke.py` actual plain HTTP1, static asset, raw tunnel, opt-in kqueue tunnel, WS: all five occupied exit2/no trap/ready/origin/labels; separately owned occupied listener still accepts exact bytes; after closing owner, same address freshly ready, no origin connection or writes. Adjacent `TunnelConfigSmoke.py <ready> kqueue` actual 14 invalid/duplicate/stale markers, structural preflight no bind/write/origin and runtime invalid marker retained, occupied now recoverable. `TunnelSmoke.py <ready>` actual duplex262,144 each, stalled origin2,097,152 exact, independent peer0.616ms, true client-first/origin-first FIN, reverse, idle/slot reuse and forced drain. No performance claim.

Mac native SHA256:
- plain `978fe54af2fe9f42dd1ee4035c1aa53af774cf8518c256dc0c62f7ea6c0e657b`
- static `365d292b56701b927bd3c6c5d5989768e03b4e3d6c2cc90f276cc18974760bff`
- tunnel `d6b1e30da44d402c6ef626948dc6d5e8c1c119fb431e729c044bd981d5834e5d`
- ready `650422b63cb8613a3baa7885ba9770e63c02654d075d4b9db8b6f72f0ddd6813`
- WS `fdb562a87ff4eecd74820aea0b0818aaf2a3f1cf7e799dc5c3f997a84fa3f565`.

## Actual Linux x64 Kiri (five additional modes)

Native musl static TLS serial, TLS dual event HTTP1, dual WSS, clear H2C, dual H2TLS. Same public core and frozen compiler; exact archived proxy base `022434e9b05d2a0125e9afd3e922d9d760d65904` with only listener source overlay. Separate trusted TLS/H2 archives and combined TLS-H2 archive from exact core checkout archive; one isolated offline Cargo target, explicit release profile, cached dependencies only. Cached x64 Python3.11.2 image `sha256:b4af746def5ed229bada1118e66b1699e631168e381d6fdb8efe572ab923f42c`, network-none, 1CPU256MiB, pids64, read-only, tmpfs `/tmp`32MiB, 40s cap. Synthetic Go certificate generator runs **inside guest**, creates absent subdir and moves six guest-only fixtures within root (private mode preserved). No host keys, no downloads. Initial attempt stopped before any gateway execution because certificate generator expected absent directory; corrected fixture only, no gateway source changes. Corrected actual all five PASS, same occupied/owner/rebind assertions, no origin, H2/H2TLS idle graceful drain exact forced0/aborted0 exit0 marker retained. Both owned archive scratch directories removed, no retry artifacts or residual containers.

This startup evidence is not a new TLS or H2 protocol/interop/performance gate; earlier distinct actual socket/stream/security receipts remain. Ordinary gateway source uses standard Wang Net/Sys, no user C FFI or explicit archive. Current frozen compiler predates the new `CWANG=0` default enforcement; its hosted runtime uses language-owned runtime C materialization. The optional TLS/H2/H3 paths explicitly require trusted standalone/combined archives and bridge; new secure startup script supplies `CWANG=1` as explicit adapter intent **only on those build commands**, not as global environment or tested CWANG policy enforcement. Stock self-contained compiler policy is a separate language gate. No host external C adapter is silently enabled by ordinary gateway source.

Exact corrected Linux SHA256:
- TLS archive `4bdde8104b7a353b3a35fb6b81ee3c56168a8dad89c6e2cadbcca0fbc592457b`
- H2 archive `cf03034a6d04de87b02ec0338c43a1e34696e1c7a70c02e0bc2f1896ce743b4f`
- combined `bebe7e77f17c219ebbb7d5c9cac9736d8e61cd68dcb26138149def262c74ae5b`
- TLS serial ELF `9fa44ddd0d5b6f50cfd40cda6c45ea9bd4e409c0a53a2643e55b771522961f37`
- TLS event ELF `75e3c2fc6368a4b3ae191ded77c1e9b9ef5c23a2e527648c187b73a3a03ae2fc`
- WSS ELF `b4ec2fb8f68bfbab943afa5d131df6548a8dd4ad47d0a0af0e8e1f5e9bf190e4`
- H2C ELF `07eda6e1c0685a9d70ec5fa0635e17f5799589e0d918b584297de8bb48157ca9`
- H2TLS ELF `6d1fbdbf02c7fbb0fa32190b6cd4f5484462077443870f4dca6398633e8f0b09`
- guest certgen `b40a0d1b029dd46025e91909a47cb5039f74aa965a8445ae6a3c19e7f1a43a5f`, fixture `2341415f6f11c63fd8d465999a0eeaaa8751387a7c2fda8f14068ec69e5fb35a`.

Overlay source SHA256: `Gateway.wang` 466dcd7f7f4f8427ea82f18057853314bcd1dc26d8489b790042dd593d3d5893; `H2Gateway.wang` 776f0d6529f26dc6a0b774695fb4580114d1b5e0ed798dec0d4f2f9a2196702e; `MainH2.wang` 98d4efaae05baf281d1ff12531e8fa8b06952db7cd074e4f47283668c408bf1b; `MainH2Tls.wang` 80123c5a66e3a805262ce1a5ff7e4d26d6129653ece488a6499e9593419dbc11; `MainStatic.wang` f45a5a30bcd11b6dfc932dcda13c522b0c7c076715d8ff22e3db2b3612e1a1d4; `MainTls.wang` 6c7ad579efa8ade55f742c35c7a7272d27aab8cef8aa26074e4a99fb3dc7bbda; `MainWebSocket.wang` e9735ad5375d6336afe1631051a6baf2f11e4ce0d62c1aeb0d8de46b580a2337; `MainWss.wang` 65ac7e74264daf48e5d71b95bf914de3b1e0239054ab65699504d9b5b1d7775e; `TunnelLaunch.wang` 17b6b21680832e34df0d14759ca6534995ca1d9c5746cc6ae17d151a64b1e4c4.

Reproduce `python3 scripts/TcpListenerStartupSmoke.py --mode plain BINARY ...` for exact built Mac binaries; secure `scripts/RunTcpListenerSecureGate.sh` with explicit `KIRI_FUNCTIONAL_APPROVED=1`, absolute `WANG_BIN`, exact `WANG_COMPILER_SHA256`, local `WANG_SOURCE` and exact public `WANG_CORE_COMMIT`, cached image. No new dependencies downloaded. Optional `RETRY_RUN_DIR` must be a fresh owned temporary destination and is retained only on failed execution for targeted rerun; remove after correction. Never use operator credentials with synthetic fixture, never compete with another user's Kiri job.

中文：10 个 TCP 模式已改为可恢复监听，Mac 五个、Linux 五个实际占用端口 exit2、无 Trap、无上游连接/敏感标签、原监听仍正常且释放后相同端口可重新启动；H2/H2TLS 空闲优雅停止 exit0。不是吞吐或所有协议、平台生产验收。CWANG1 仅显式可选适配器构建意图，当前编译器未验证默认 CWANG0 策略。
