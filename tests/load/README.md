# Release 0 Load And Soak Gate

The dependency-free Go load generator exercises the real control-plane Relay
Key issuance flow and the OpenAI Responses-compatible gateway endpoint.

Full acceptance profiles:

- non-stream: 500 RPS for 10 minutes;
- SSE: 1,000 concurrent clients continuously reconnecting for 10 minutes.

Run both profiles from the project root:

```powershell
.\scripts\load\run-load.ps1
```

Run the short local preflight:

```powershell
.\scripts\load\run-load.ps1 -Quick
```

Reports are written to `output/load/`. A report passes only when request error
rate, P95 latency, achieved rate/concurrency, container health/memory, and the
load process goroutine plus FD/handle trends satisfy their thresholds. Docker
metrics are required by default; missing services or probes fail closed.
