# Filing fixtures

| File | Provenance |
| --- | --- |
| `form4-nvda.xml` | Unmodified SEC Form 4 XML, NVIDIA CIK 1045810, accession 0001197647-26-000011, filed 2026-10-09. [Original XML](https://www.sec.gov/Archives/edgar/data/1045810/000119764726000011/wk-form4_1791579847.xml). Contains one non-derivative gift, two non-derivative holding records, and an empty derivative table; only the transaction is parsed. |
| `form4-submissions.json` | First three Form 4 entries, four parallel arrays retained from [NVIDIA submissions](https://data.sec.gov/submissions/CIK0001045810.json), fetched 2026-10-28. |
| `analyst-recommendations.json` | Synthetic seven-month fixture using the recommendation response fields from the [official API documentation](https://finnhub.io/docs/api/recommendation-trends). Counts are test inputs, not live analyst observations. The live credential probe was not completed. |
