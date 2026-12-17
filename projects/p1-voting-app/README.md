# Voting App on Kubernetes

## Overview

A poll with two options. People vote on one page and watch live results on another. Everything runs in the `vote-app` namespace.

```
 browser :30080                                        browser :30081
      |                                                      |
      v                                                      v
+-----------+     +-------+     +--------+     +------+     +--------+
| vote (x3) | --> | redis | --> | worker | --> |  db  | <-- | result |
| NodePort  |     |  :6379|     |        |     | :5432|     |NodePort|
+-----------+     +-------+     +--------+     +------+     +--------+
      ^                              ^             ^
 vote-config                   waits for db   db-credentials
 (ConfigMap)                (init container)     (Secret)
```

| Path | Contents |
|---|---|
| `00-namespace.yaml` | Namespace, named so that it is applied first |
| `config/` | Poll options, and an example of the Secret's shape |
| `data/` | redis and Postgres, each a Deployment with a ClusterIP Service |
| `apps/` | vote and result (Deployment with NodePort), and worker (Deployment only) |
| `jobs/` | Heartbeat every minute, database dump every 10 minutes |

## Prerequisites

- Docker, `kubectl` and [kind](https://kind.sigs.k8s.io/). Tested with kind v0.33.0 and Kubernetes v1.37.0.
- `curl` and `make` for the optional smoke test.
- Free local ports 30080 and 30081.
- A kind cluster that maps those two ports to localhost. If you do not have one:

```bash
cat <<'EOF' | kind create cluster --name k8s-course --wait 2m --config -
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
    extraPortMappings:
      - containerPort: 30080
        hostPort: 30080
      - containerPort: 30081
        hostPort: 30081
EOF
```

## Run

From the root of the repository:

```bash
# 1. The namespace must exist before the Secret
kubectl apply -f projects/p1-voting-app/00-namespace.yaml

# 2. Database credentials. The sample images have postgres/postgres built in, so use these values.
kubectl create secret generic db-credentials -n vote-app \
  --from-literal=POSTGRES_USER=postgres \
  --from-literal=POSTGRES_PASSWORD=postgres

# 3. Everything else
kubectl apply -f projects/p1-voting-app -R
kubectl wait -n vote-app --for=condition=Available deploy --all --timeout=300s
```

Or run `make up` in this folder, which does the same.

- Vote: http://localhost:30080
- Results: http://localhost:30081

On minikube, use the address from `minikube ip` instead of `localhost`.

## Verify

1. Vote at http://localhost:30080 and check that http://localhost:30081 updates.
2. Check that the votes are in Postgres:

```bash
kubectl exec -n vote-app deploy/db -- psql -U postgres -c 'select vote, count(*) from votes group by vote;'
```

Or run `make test` in this folder. It casts one vote for the first option and confirms that it is stored.
Each browser counts once: voting again changes your vote.

## Change the poll

1. Edit `OPTION_A` and `OPTION_B` in `config/vote-config.yaml`.
2. Apply the file and restart vote, because environment variables are only read at start-up:

```bash
kubectl apply -f projects/p1-voting-app/config/vote-config.yaml
kubectl rollout restart -n vote-app deploy/vote
kubectl annotate -n vote-app deploy/vote kubernetes.io/change-cause="describe the change" --overwrite
kubectl rollout status -n vote-app deploy/vote
```

Existing votes are kept, and count towards the new options.

## Release and roll back

To release a new version, edit the image and `kubernetes.io/change-cause` in `apps/vote.yaml`, then:

```bash
kubectl apply -f projects/p1-voting-app/apps/vote.yaml
kubectl rollout status -n vote-app deploy/vote
```

To roll back:

```bash
kubectl rollout history -n vote-app deploy/vote
kubectl rollout undo -n vote-app deploy/vote
```

Then set `apps/vote.yaml` back to the old image too. Otherwise the next `kubectl apply` releases the new version again.

Rolling back does not restore old poll options, because those are in the ConfigMap.

## Tear down

```bash
kubectl delete namespace vote-app     # or: make down
kubectl get all -A | grep vote        # should print nothing
```

This also deletes the Secret and all votes. To remove the cluster as well: `kind delete cluster --name k8s-course`.

## Known limitations

- **Votes are lost when the db Pod is replaced**, because it uses an `emptyDir` volume. Chapter 9 fixes this.
- **Backups are not kept.** The dump is deleted with its Pod; the job only proves that dumping works.
- **The database password cannot be changed**, because the sample images have `postgres`/`postgres` built in.
- **redis and db run as single Pods**, so voting or results stop briefly if one of them restarts.
- **The result page always says Cats and Dogs.** Those labels are fixed in the image: Cats is option A, Dogs is option B.
- **`vote:before` and `vote:after` are currently the same image on Docker Hub**, so a release shows no visible change.
- **The worker image is only used as `latest`**, so a later pull could bring in a different version.
