#!/bin/bash
# Copied from grafana/otel-lgtm:0.11.15 /otel-lgtm/run-prometheus.sh.
# Re-check the stock script on every OTEL_LGTM_VERSION bump and preserve its flags.
# Local addition: an optional browser-facing URL. Prometheus 3.x expands
# environment variables in external_labels unconditionally.
source ./logging.sh

args=(
  --web.enable-remote-write-receiver
  --web.enable-otlp-receiver
  --enable-feature=exemplar-storage
  --enable-feature=native-histograms
  --storage.tsdb.path=/data/prometheus
  --storage.tsdb.retention.time=${PROMETHEUS_RETENTION_TIME:-15d}
  --storage.tsdb.retention.size=${PROMETHEUS_RETENTION_SIZE:-20GB}
  --config.file=./prometheus.yaml
)
if [[ -n "${PROMETHEUS_EXTERNAL_URL:-}" ]]; then
  # Keep the image's readiness probe and internal scrape/API paths at /.
  args+=("--web.external-url=${PROMETHEUS_EXTERNAL_URL}" --web.route-prefix=/)
fi
run_with_logging "Prometheus ${PROMETHEUS_VERSION}" "${ENABLE_LOGS_PROMETHEUS:-false}" ./prometheus/prometheus "${args[@]}"
