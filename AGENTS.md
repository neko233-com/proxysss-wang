# Agent workflow

Before modifying or using this project, read the repository skill at [.agents/skills/proxysss-wang/SKILL.md](.agents/skills/proxysss-wang/SKILL.md). Read [PLAN.md](PLAN.md) for current checked contracts and [bench/README.md](bench/README.md) for exact receipts. The verified feature scope is intentionally narrower than production proxysss.

Develop on the user-approved main checkout, preserve unrelated edits, validate only the changed contract until the integrated release gate, update evidence, and push each verified stable stage when authorized. Do not use GitHub Actions or paid infrastructure for ordinary verification.

## Native toolchain policy

All ordinary validation must explicitly use `CWANG=0`, including VM/WBC/native, build, and release verification. Do not silently retry with `CWANG=1`, download a compiler, or use installed C tools to hide a stock-provider failure. The current bounded stock providers do not establish full gateway compatibility. Report a rejected case as unsupported/pending and improve Wang. Official TLS/H2/H3/QUIC has an initial verified Linux x64 musl stock0 provider in Wang core `72c7ea10`; other platform/feature gaps remain explicit. Use `scripts/RunStockSecureLinuxAcceptance.sh` with exact prebuilt independent peers. Historical `CWANG=1` adapter drivers are disabled unless `WANG_EXTERNAL_PROVIDER_DIAGNOSTIC=1` is explicitly set, never default or proof of stock acceptance.
