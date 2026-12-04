# Third-party notices

## TradingView Lightweight Charts

Version 4.2.3. [Apache License 2.0](web/public/licenses/lightweight-charts-LICENSE.txt). The pinned notice, reproduced verbatim, is also [included in browser and native builds](web/public/licenses/lightweight-charts-NOTICE.txt).

```text
TradingView Lightweight Charts™
Copyright (с) 2024 TradingView, Inc. https://www.tradingview.com/
```

[TradingView](https://www.tradingview.com/) · [Upstream NOTICE](https://raw.githubusercontent.com/tradingview/lightweight-charts/v4.2.3/NOTICE)

## OpenCC

The scan text mapping uses a subset of the simplified-to-traditional character dictionary from OpenCC at commit `fae2a0a911c30764e669a7d8b0591cd8e852934a`. The mapping selects only the character pairs needed by this project. [Mapping provenance](internal/scan/testdata/guard_traditional.tsv) · [Apache License 2.0](internal/scan/testdata/opencc-LICENSE)

## jieba

The Chinese unit audit fixture contains word counts and selected entries from the jieba dictionary at commit `67fa2e36e72f69d9134b8a1037b83fbb070b9775`. Copyright (c) 2013 Sun Junyi. [Fixture provenance](internal/scan/testdata/chinese_unit_audit.tsv) · [MIT License](https://github.com/fxsjy/jieba/blob/67fa2e36e72f69d9134b8a1037b83fbb070b9775/LICENSE)

## Capital41

The strategy library uses material from Capital41, pinned in [the upstream source record](third_party/capital41/README.md). Copyright (c) 2026 Capital41. [MIT License](third_party/capital41/LICENSE)

## Frontend build dependencies

| Packages | Terms |
| --- | --- |
| `lightningcss@1.32.0` and its Android, Darwin, FreeBSD, Linux, and Windows platform packages at the same version | MPL-2.0. [Licence](https://www.mozilla.org/MPL/2.0/) · [Source at 1.32.0](https://github.com/parcel-bundler/lightningcss/tree/v1.32.0). The project uses the unmodified packages pinned in the web lockfile. |
| `caniuse-lite@1.0.30001816` | Browser compatibility data from the Can I Use and caniuse-lite contributors, used unmodified for the frontend build. [Upstream package](https://www.npmjs.com/package/caniuse-lite/v/1.0.30001816) · [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/) |
| `chownr@3.0.0`, `glob@13.0.6`, `minimatch@10.2.5`, `minipass@7.1.3`, `package-json-from-dist@1.0.1`, `path-scurry@2.0.2`, `lru-cache@11.5.2`, `rimraf@6.1.3`, `tar@7.5.22`, `yallist@5.0.0` | [Blue Oak Model License 1.0.0](https://blueoakcouncil.org/license/1.0.0) |
