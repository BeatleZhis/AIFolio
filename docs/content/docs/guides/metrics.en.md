---
title: View metrics and connect the dashboard
weight: 38
---

`/metrics` serves metrics in the Prometheus format on the application host. In `cluster` mode the worker exports its own metrics on port `9090`. The metrics that exist are in the section [Metrics]({{< relref "/docs/reference/metrics.md" >}}).

## Collect the metrics

- Prometheus Operator: enable `serviceMonitor.enabled: true`.
- VictoriaMetrics (`vmagent`): enable `vmServiceScrape.enabled: true`.
- Another scraper: add its namespace to `networkPolicy.metricsNamespaces` and scrape the API service port. In `cluster` mode, also scrape port `9090` of the worker pods.

## Connect the Grafana dashboard

The chart puts the ready dashboard **AIFolio** (`deploy/helm/aifolio-chart/dashboards/aifolio.json`) in a ConfigMap with the label `grafana_dashboard: "1"`. The Grafana sidecar from kube-prometheus-stack (`grafana.sidecar.dashboards.enabled`) picks up the ConfigMap itself and reimports the dashboard when the chart changes. The sidecar often watches only its own namespace. In this case, put the ConfigMap in the Grafana namespace:

```yaml
dashboards:
  namespace: monitoring      # Grafana namespace
```

Check the result: Grafana now has the AIFolio dashboard with panels for the queue, renders, access denials, errors and page sizes. The thresholds on the panels show when the render "stops" or the queue grows.

## Change the dashboard

The dashboard is a part of the chart, not a Grafana setting. Edit it in `dashboards/aifolio.json` and check it with the script `deploy/helm/test-dashboard.sh <prometheus-url> --data` against a real Prometheus. Edits in the Grafana interface are erased at the next chart update.
