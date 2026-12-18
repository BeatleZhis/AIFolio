---
title: Смотреть метрики и подключить дашборд
weight: 38
---

`/metrics` отдаёт Prometheus-формат на хосте приложения; в `cluster` воркер экспортирует собственные метрики на порту `9090`. Что в них — [Метрики]({{< relref "/docs/reference/metrics.md" >}}).

## Собирать метрики

- Prometheus Operator: `serviceMonitor.enabled: true`.
- VictoriaMetrics (`vmagent`): `vmServiceScrape.enabled: true`.
- Другой сборщик: добавьте его пространство в `networkPolicy.metricsNamespaces` и скрейпите сервисный порт API (и `9090` подов воркера в `cluster`).

## Подключить дашборд Grafana

Чарт кладёт готовый дашборд **AIFolio** (`deploy/helm/aifolio-chart/dashboards/aifolio.json`) ConfigMap'ом с меткой `grafana_dashboard: "1"`. Sidecar Grafana из kube-prometheus-stack (`grafana.sidecar.dashboards.enabled`) подхватывает его сам и переимпортирует при изменении чарта. Sidecar часто следит только за своим пространством — тогда положите ConfigMap туда:

```yaml
dashboards:
  namespace: monitoring      # пространство Grafana
```

Проверить: в Grafana появился дашборд AIFolio с панелями очереди, рендеров, отказов доступа, ошибок и размеров страниц; пороги показывают, когда рендер «встал» или очередь растёт.

## Изменить дашборд

Дашборд — часть чарта, а не Grafana: правится в `dashboards/aifolio.json` и проверяется `deploy/helm/test-dashboard.sh <prometheus-url> --data` против настоящего Prometheus. Правки в интерфейсе Grafana будут затёрты при следующем обновлении чарта.
