#!/usr/bin/env python3
"""One-off, after `helm install --take-ownership`: drop kubectl as a field owner of the release's objects.

Objects first made with `kubectl apply` keep kubectl as a co-owner of their fields, so a later
`helm upgrade` fails with "conflicts with kubectl-client-side-apply". Spec and data are not changed.
"""
import json
import subprocess

RELEASE, NS = "vote", "vote-app"
LAST_APPLIED = "kubectl.kubernetes.io/last-applied-configuration"

manifest = subprocess.run(["helm", "get", "manifest", RELEASE, "-n", NS],
                          check=True, capture_output=True, text=True).stdout
live = subprocess.run(["kubectl", "get", "-n", NS, "--show-managed-fields", "-o", "json", "-f", "-"],
                      input=manifest, check=True, capture_output=True, text=True).stdout

for obj in json.loads(live)["items"]:
    meta = obj["metadata"]
    owners = meta.get("managedFields", [])
    keep = [o for o in owners if not o["manager"].startswith("kubectl")]
    if len(keep) == len(owners):
        continue
    patch = [
        {"op": "test", "path": "/metadata/resourceVersion", "value": meta["resourceVersion"]},
        {"op": "replace", "path": "/metadata/managedFields", "value": keep},
    ]
    if LAST_APPLIED in meta.get("annotations", {}):
        patch.append({"op": "remove", "path": "/metadata/annotations/" + LAST_APPLIED.replace("/", "~1")})
    group = obj["apiVersion"].rpartition("/")[0]
    kind = f'{obj["kind"]}.{obj["apiVersion"].rpartition("/")[2]}.{group}' if group else obj["kind"]
    subprocess.run(["kubectl", "patch", kind, meta["name"], "-n", NS, "--type=json", "-p", json.dumps(patch)],
                   check=True)
