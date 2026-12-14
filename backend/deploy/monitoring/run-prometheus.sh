#!/bin/bash
# Copied from grafana/otel-lgtm:0.11.15 /otel-lgtm/run-prometheus.sh.
# Re-check the stock script on every OTEL_LGTM_VERSION bump and preserve its flags.
# Local additions: external-label expansion and an optional browser-facing URL.
source ./logging.sh

args=(
  --web.enable-remote-write-receiver
  --web.enable-otlp-receiver
  --enable-feature=exemplar-storage
  --enable-feature=native-histograms
  --storage.tsdb.path=/data/prometheus
  --config.file=./prometheus.yaml
  --enable-feature=expand-external-labels
)
if [[ -n "${PROMETHEUS_EXTERNAL_URL:-}" ]]; then
  # Keep the image's readiness probe and internal scrape/API paths at /.
  args+=("--web.external-url=${PROMETHEUS_EXTERNAL_URL}" --web.route-prefix=/)
fi
run_with_logging "Prometheus ${PROMETHEUS_VERSION}" "${ENABLE_LOGS_PROMETHEUS:-false}" ./prometheus/prometheus "${args[@]}"
