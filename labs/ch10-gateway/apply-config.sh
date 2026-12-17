#!/usr/bin/env bash
# Writes the sha256 of vote-config.yaml into the vote Pod template, then applies both files.
# A changed ConfigMap changes the template, so Kubernetes starts a rollout by itself.
set -euo pipefail
cd "$(dirname "$0")"

sum=$(sha256sum vote-config.yaml | cut -d' ' -f1)
grep -q 'checksum/config:' vote-deployment.yaml || { echo "checksum/config annotation missing" >&2; exit 1; }
sed -i -E "s|(checksum/config:).*|\1 \"$sum\"|" vote-deployment.yaml

kubectl apply -f vote-config.yaml -f vote-deployment.yaml
kubectl rollout status -n vote-app deploy/vote --timeout=120s
