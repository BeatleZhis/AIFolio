---
title: Смотреть метрики и подключить дашборд
weight: 38
---

`/metrics` отдаёт метрики в формате Prometheus на хосте приложения. В режиме `cluster` воркер экспортирует собственные метрики на порту `9090`. Какие метрики есть — в разделе [Метрики]({{< relref "/docs/reference/metrics.md" >}}).

## Собрать метрики

- Prometheus Operator: включите `serviceMonitor.enabled: true`.
- VictoriaMetrics (`vmagent`): включите `vmServiceScrape.enabled: true`.
- Другой сборщик: добавьте его пространство в `networkPolicy.metricsNamespaces` и скрейпите сервисный порт API. В режиме `cluster` скрейпите также порт `9090` подов воркера.

## Подключить дашборд Grafana

Чарт кладёт готовый дашборд **AIFolio** (`deploy/helm/aifolio-chart/dashboards/aifolio.json`) в ConfigMap с меткой `grafana_dashboard: "1"`. Sidecar Grafana из kube-prometheus-stack (`grafana.sidecar.dashboards.enabled`) подхватывает ConfigMap сам и переимпортирует дашборд при изменении чарта. Sidecar часто следит только за своим пространством. В этом случае положите ConfigMap в пространство Grafana:

```yaml
dashboards:
  namespace: monitoring      # пространство Grafana
```

Проверьте результат: в Grafana появился дашборд AIFolio с панелями очереди, рендеров, отказов доступа, ошибок и размеров страниц. Пороги на панелях показывают, когда рендер «встал» или очередь растёт.

## Изменить дашборд

Дашборд — часть чарта, а не настройка Grafana. Правьте его в `dashboards/aifolio.json` и проверяйте скриптом `deploy/helm/test-dashboard.sh <prometheus-url> --data` против настоящего Prometheus. Правки в интерфейсе Grafana затираются при следующем обновлении чарта.
