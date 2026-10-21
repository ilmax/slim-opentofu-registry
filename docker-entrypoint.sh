#!/bin/sh
set -eu

# Audience may be empty on first deploy (before the Authorized Integration
# exists). Nginx still starts so the Docsify shell / discovery doc are
# reachable; SPIFFE-authenticated refresh is skipped until it's set.
export SPIFFE_ENDPOINT_SOCKET="${SPIFFE_ENDPOINT_SOCKET:-unix:///spiffe-workload-api/spire-agent.sock}"

# No secrets to substitute — keep the template as the live config.
cp /etc/nginx/conf.d/default.conf.template /etc/nginx/conf.d/default.conf

# Blocking first refresh so docs/registry exist before nginx accepts traffic.
# Then `refresh serve` owns the hourly loop + POST /refresh on loopback.
/usr/local/bin/refresh
/usr/local/bin/refresh serve &

exec nginx -g 'daemon off;'
