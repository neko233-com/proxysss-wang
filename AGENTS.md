# Agent workflow

Before modifying or using this project, read the repository skill at [.agents/skills/proxysss-wang/SKILL.md](.agents/skills/proxysss-wang/SKILL.md). Read [PLAN.md](PLAN.md) for current checked contracts and [bench/README.md](bench/README.md) for exact receipts. The verified feature scope is intentionally narrower than production proxysss.

Develop on the user-approved main checkout, preserve unrelated edits, validate only the changed contract until the integrated release gate, update evidence, and push each verified stable stage when authorized. Do not use GitHub Actions or paid infrastructure for ordinary verification.

## Native toolchain policy

All ordinary validation must explicitly use `CWANG=0`, including VM/WBC/native, build, and release verification. Do not silently retry with `CWANG=1`, download a compiler, or use installed C tools to hide a stock-provider failure. The current bounded stock providers do not establish full gateway compatibility. Report a rejected case as unsupported/pending and improve Wang. Official TLS/H2/H3/QUIC must ultimately support `CWANG=0`; the current explicitly opt-in operator archives and `CWANG=1` adapter gates are temporary separate compatibility diagnostics, never the default or proof of stock acceptance.
