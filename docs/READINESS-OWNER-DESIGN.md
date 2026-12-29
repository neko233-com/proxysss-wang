# Persistent native TCP readiness owner (Linux opt-in shipped; broader design)

## Measured motivation and boundaries

Own-child Mac ARM64 wall-stack sample of current raw tunnel (2,021 samples): poll1540 (blocked/wait included), recvfrom259, sendto132. Non-poll samples are largely kernel I/O, not proof of CPU cycle attribution. Existing batch poll lifetime pins avoid fd dup and repeated per-socket locking, but still marshal a 65-record readiness array and ask the kernel to inspect it every wake. Early-ready scan optimization regressed and was rejected.

Independent native Mac C diagnostic (bench/ReadinessKernelMac.c) uses 32 actual loopback TCP pairs + listener, one unread byte always ready, all other watched descriptors idle, level-triggered zero-timeout poll versus already registered kqueue. Mirrored process CPU clocks, no Wang runtime or network throughput claim:

| Watched | poll CPU ns/call rounds | kqueue CPU ns/call rounds |
|---:|---:|---:|
| 1 | 402.13 / 399.60 | 185.60 / 182.37 |
| 65 | 8540.53 / 8666.33 | 183.17 / 180.70 |

30,000 iterations per sample, exact one ready identity and same retained byte verified, cleanup. This is strong motivation to avoid re-registering/querying every idle descriptor on Mac; not a Linux epoll or application throughput measurement. Source 5c3d399f5def63eb4c2e324159386c208b1ec6a733e3251a745474985220e41a, native diagnostic 4e4612fcd88097d7e3a373a4558c70bea01614236f07dc54e869e480241bdfbc. Reproduce with clang -O2 -Wall -Wextra -Werror bench/ReadinessKernelMac.c -o <owned scratch>/kernel; run exact output path, no Kiri.

## Proposed opt-in API

The exact checked API below shipped in Wang public `65e6d65f778cdf8aa5486ff6b3dc23f7a8e5d3ea` using a separate native host symbol (no legacy syscall IDs). Existing TcpPoll contract and its duplicate-record semantics stay unchanged. Native Linux x64 GNU/musl epoll first, Apple arm64 kqueue later `a9bc9476`; Windows IOCP/dependent backend and VM/WBC/wasm remain unsupported until explicit evidence. No silent fallback or default behavior change.

- Net.TcpReadyCreate(capacity:int32) -> Result<int64,string>: capacity1..256, process owner cap16 (max4096 total slots), distinct monotonic opaque owner ID namespace, checked InvalidCapacity/CapacityExceeded/IoError. Kernel interest set created with CLOEXEC and a dedicated nonblocking wake fd. Not a socket handle or user pointer.
- Net.TcpReadySet(owner:int64,slot:int32,socket:int64,interest:int32) -> int32: 1 applied/idempotent, -2 invalid/error. Exact READ1/WRITE2 mask; socket0+interest0 removes slot, no ownership of socket transferred. Only existing nonblocking TCP listener/stream, pending WRITE only, no UDP or duplicate same socket across owners/slots. No silent arbitrary descriptor registrations. Disabling interest removes registration. Failed update preserves prior live state where kernel change was not made; irreversible partial failure marks readiness owner failed and closes its registrations, no misleading live state.
- Net.TcpReadyWait(owner:int64,output:bytes,timeoutMs:int32) -> int32: one waiter per owner; exact owned mutable byte buffer capacity*16, timeout0..1000ms. Returns nonnegative number of compact records; -2 invalid/owner closed/OS failure. Only first returned records valid, never interpret stale tail. Each record 16B LE: slot u32, mask u32 (READ1/WRITE2/HUP4/ERROR8/INVALID16), exact logical socket i64. No user descriptor pointers; interest-masked level triggers, no ET/ONESHOT, kernel order unspecified. Merge duplicate kernel events per slot, no dropped ready edge; level readiness persists. No poll-time all-descriptor marshaling/dup/pins. Connection half-close remains independently valid; do not infer full close from read EOF.
- Net.TcpReadyClose(owner:int64) -> int32: release registrations and wake any waiter, do not close live socket handles. 1 success, -2 stale/invalid; no abort of unrelated owner. Socket Net.Close remains authoritative and triggers registration invalidation, ownership does not persist past closed socket.

## Lifetime, stale events and resource safety

Use existing POSIX socket hash registry guard for owner tables and all kernel control operations. Owner slot stores logical socket ID, interest and registration-generation token; socket stores one readiness-owner backreference (no duplicate across owners/slots), no persistent FD duplicates or pinned raw socket beyond logical close. Linux epoll_ctl ADD/MOD/DEL called under guard while original socket object live, before descriptor is retired; epoll data.u64 is opaque generation token, not address. Token packs slot low8 bits + monotonic nonzero generation upper bits (fail closed at exhaustion), so wait lookup is O(1); special wake token0. Reserve monotonic owner ID namespace (e.g. tagged positive band below held file namespace, reserve range from socket allocation; never reuse). Explicitly validate namespace/stale IDs and append-only ABI numbers.

Owner Wait acquires one bounded owner lease/wait flag under guard then releases guard for epoll_wait; timeout absolute monotonic (EINTR recomputes remaining, no extension). Mapping/validation again under same guard after wait: slot token, exact logical ID, interest and current socket lifetime/mode must still match. Do not hand kernel fd to Wang. Unknown/stale kernel token dropped; no use-after-free or retargeted recycled fd. A socket Net.Close hook under guard removes registration (DEL before actual fd close), clears socket backreference, records pending INVALID with exact old logical ID, signals wake. No persistent pin preventing close. If a close races after output validation, returned logical ID may be stale and subsequent checked I/O fails safely, never addressed to reused fd; explicit owner serialization required for socket data operations. Socket replacement/disable by owner clears pending old record and rotates generation. Pending invalid bitset (max256) scanned only when nonzero; wake eventfd drains bounded; merge invalid+ready into at most one output per slot. External close should wake even listener/pending when shutdown would not; EAGAIN on wake already sufficient; other wake failures mark owner failed, max timeout1s remains. Owner close marks removed, detaches live registrations, wakes; owner kernel fd and wake fd not actually closed/reused until last in-flight wait exits. No separate long-lived worker or global machine state.

For initial Linux adapter use level EPOLLIN/EPOLLOUT and implicit ERR/HUP; no EPOLLET one-shot or unconditional RDHUP semantics. Preserve interest mask, read EOF and write-half-close contract. Pending socket connects transition while guarded; failed/nonblocking mode mismatch invalidates watch. A watched socket may not be changed to blocking mode by another caller; refuse that mode change while registered, release registration explicitly before changing. No automatic ownership transfer. Lock hold spans only bounded metadata checks and nonblocking kernel control, never epoll_wait. Kernel errors should fail the affected owner closed, not corrupt another socket or process. At most 16 owners × 256 slots, exact allocation and cleanup; no user-sized unchecked buffer. A strict native frontend enforces exact widths and owned-output mutation, runtime bounds/namespace checks repeated; unsupported source modes fail closed at checker/lower/ABI boundary. Use separate checked host call dispatch, do not tunnel operation names via erased arbitrary types.

Mac backend eventually same API using level kqueue EVFILT_READ/WRITE, EVFILT_USER wake, merge duplicated filters by slot; partial registration changes require explicit rollback or fail closed owner. Never claim Mac/Windows support until actual independent executable proof. Keep generic TcpPoll unchanged for all backends.

## Staged proof

1. Isolated Linux adapter/native fixture first, using existing lifetime-safe socket registry, no shared source changes until parent explicit handoff. Test tiny actual loopback64B, listener/pending/connect, idle timeout, exact READ/WRITE masks, simultaneous ready slots and kernel ordering/dedupe deterministic application accounting, interest disabled, stale owner/token/slot, duplicate/wrong-kind/blocking socket, explicit half-close/reverse, close during wait wake and no reused fd; owner close during wait and allocation cap. Direct C negative and FD baseline, exact source and static Kiri x64 no external network. No heavy full suite or performance claim.
2. Wire exact checked frontend and opt-in raw TCP tunnel readiness mode preserving default TcpPoll, all existing fixed windows/backpressure/cancellation/drain/half-close. Test actual Wang native with independent Go fixture; unsupported VM/WBC/other targets rejected, no silent fallback. Fresh source marker cross-target assets only if changed; no unsupported claim.
3. One frozen compiler/source same-run old-vs-new 32-peer bounded fixture (real two stalled producers, all bytes/error/low-rate/FD/memory gates) and independent Go reference, then retain only measured improvement with no scoped safety regression. Profile on-CPU/syscalls/registration count independently, repeat only justified changes. Mac kqueue separate native proof, then Windows strategy. No extrapolation to public traffic/production or throughput on untested hardware.

## Isolated Linux prototype evidence

The first C-only stage is now actual: [bounded proof and exact receipt](../bench/epoll-owner-proof/README.md).
Linux x64 Kiri network-none (1CPU/128MiB), real loopback and exact registry
input, 64/64 socket-close wakes, 64/64 owner-close wakes, 64/64 forced reuse
of the fixture's own descriptor with fresh logical IDs, FD8→8. This historical prototype predates typed lowering; its draft ERR/HUP bit order was corrected to match existing TcpPoll before shipment.


## Integrated Linux native and gateway

Wang public `65e6d65f778cdf8aa5486ff6b3dc23f7a8e5d3ea`: actual native
GNU and musl Linux x64, checked byte owner and explicit unsupported backend
gates, exact logical close/FD reuse fixture passed, adjacent poll pins intact.
Gateway opt-in `MainTunnelReady.wang` shares fixed config and duplex Slot
with portable default; registration only changes on interest transitions,
bounded compact pair dispatch and each ready pair one step per wait. No
unconditional default switch. Actual independent Linux Go functional and
matched 8-round performance receipt in `bench/README.md`: robust lower CPU,
variable throughput and still below Go. Windows and production soak remain
open, as does matched Mac app throughput.

## Apple arm64 isolated prototype follow-up

Actual [Mac kqueue C proof](../bench/kqueue-owner-proof/README.md) against exact
public Linux owner source: socket-close and owner-close wakes64/64 each,
same own descriptor reuse64/64, FD4→4, full HUP4 versus single-FIN reverse,
READ/WRITE filter merge, stale filter update, interrupted bounded wait, two
INVALID records and CLOEXEC. Uses EVFILT_USER and EV_RECEIPT; rare EOF probes
same guarded descriptor zero-timeout poll for exact HUP semantics, not a hot
all-FD scan. This initial prototype was C-only; the following checked native
Wang and gateway extension is separately verified.

## Actual Apple arm64 checked gateway extension

Wang source `a9bc9476719ea5a2ee35ecdc4666c557769afc47`, frozen 1.0.10
compiler SHA256 `dcee34b3f4430bebaf7f98d6fcbb113dc14ac52384b86045896c75bf55cc0934`.
Core actual Mac native Wang and same C close/FD-reuse64/64/64 FD4→4, merged
READ+WRITE/stale WRITE/EINTR/two INVALID, adjacent poll+I/O pins128+128.
Final Linux x64 musl same three actual Kiri gates, FD12→12, no residual
container. Explicit source VM, WBC, Win64 target reject; no default switch.

Actual Mac opt-in native `MainTunnelReady.wang` executable SHA256
`1c070382d9bd7110c3cf3f1b58d073d6b5b701d6684b34b941970955ac5f458c`.
`TunnelConfigSmoke.py <binary> kqueue` confirms config-only occupied bind,
no writes/origin traffic, 14 malformed/duplicate/stale marker rejections,
runtime invalid/dangling marker forced drain retains marker, records
historical legacy occupied TCP runtime trap (now superseded by checked listener `db54b244`, see [actual startup](TCP-LISTENER-STARTUP.md)). The report
uses `readiness_backend:kqueue` and `readiness_verified:false`: it is only
structural preflight. `TunnelSmoke.py <binary>` independently verifies
262,144 bytes each direction, stalled-origin 2,097,152 exact, independent
peer 0.427ms, forced drain, idle/slot reuse, client-first and origin-first
FIN with reverse completion. No matched Mac throughput/production claim,
no default change; Linux prior measured A/B is a distinct receipt.
