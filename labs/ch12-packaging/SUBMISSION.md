# Lab 12: Package the voting app

Cluster: minikube, single node, Kubernetes v1.37.0, Helm v4.3.3, CloudNativePG 1.31.0.

Chart: https://github.com/lokeshchauhan2801/voting-app-deploy/compare/main...lab-12-helm-chart
(replace with the pull request link once it is open)

The Chapter 9 and 11 labs were not done yet, so the chart starts from the Chapter 10 app. The `emptyDir` database was
replaced by a CloudNativePG `Cluster`: three replicas of the old Deployment would have been three unrelated databases.

## 1. Third-party chart

```bash
C=oci://ghcr.io/stefanprodan/charts/podinfo
helm install demo $C --version 7.0.0 -n podinfo --create-namespace --set ui.message="Hello from Helm" --wait
helm upgrade demo $C --version 7.0.0 -n podinfo --set ui.message="Upgraded with Helm" --wait
helm rollback demo 1 -n podinfo --wait
```

```
$ helm history demo -n podinfo
REVISION  STATUS      CHART          DESCRIPTION
1         superseded  podinfo-7.0.0  Install complete
2         superseded  podinfo-7.0.0  Upgrade complete
3         deployed    podinfo-7.0.0  Rollback to 1
```

The message served by the app changed to "Upgraded with Helm" and back to "Hello from Helm".

## 2. Chart

`helm lint --strict` passes with both values files. With dev values, `helm template` renders 16 objects: 5 Deployments,
5 Services, the database Cluster, the ConfigMap, EnvoyProxy, Gateway and 2 HTTPRoutes. The database Secret is created by
command and is not in the chart.

## 3. Dev and prod values

| | dev | prod |
|---|---|---|
| vote replicas | 1 | 3 |
| Database instances | 1 | 3 |
| Disruption budget for the database | off | on |
| vote and result tag | `before` | `after` |
| Canary (Deployment, Service, route rules) | yes, 10% | no |

<details><summary>Diff of the two renders (dev is -, prod is +)</summary>

```diff
@@ -87,22 +86,0 @@
-# Source: voting-app/templates/vote-canary.yaml
-apiVersion: v1
-kind: Service
-metadata:
-  name: vote-canary
-  namespace: vote-app
-  labels:
-    app: vote-canary
-    app.kubernetes.io/part-of: voting-app
-    app.kubernetes.io/instance: vote
-    app.kubernetes.io/managed-by: Helm
-    helm.sh/chart: voting-app-0.1.0
-spec:
-  type: ClusterIP
-  selector:
-    app: vote-canary
-  ports:
-    - name: http
-      port: 80
-      targetPort: http
-
----
@@ -199,53 +177 @@
-          image: "dockersamples/examplevotingapp_result:before"
-          ports:
-            - name: http
-              containerPort: 80
-          readinessProbe:
-            httpGet:
-              path: /
-              port: http
-            periodSeconds: 3
-          resources:
-            limits:
-              memory: 256Mi
-            requests:
-              cpu: 50m
-              memory: 128Mi
-
----
-# Source: voting-app/templates/vote-canary.yaml
-apiVersion: apps/v1
-kind: Deployment
-metadata:
-  name: vote-canary
-  namespace: vote-app
-  labels:
-    app: vote-canary
-    app.kubernetes.io/part-of: voting-app
-    app.kubernetes.io/instance: vote
-    app.kubernetes.io/managed-by: Helm
-    helm.sh/chart: voting-app-0.1.0
-spec:
-  replicas: 1
-  strategy:
-    type: RollingUpdate
-    rollingUpdate:
-      maxSurge: 1
-      maxUnavailable: 0
-  selector:
-    matchLabels:
-      app: vote-canary
-  template:
-    metadata:
-      annotations:
-        checksum/config: 10eb047d644be6afdb1dd2c2d84f7960012bdb18c15a042481d6d9a570f9959a
-      labels:
-        app: vote-canary
-        app.kubernetes.io/part-of: voting-app
-    spec:
-      containers:
-        - name: vote
-          image: "dockersamples/examplevotingapp_vote:after"
-          envFrom:
-            - configMapRef:
-                name: vote-config
+          image: "dockersamples/examplevotingapp_result:after"
@@ -260,5 +185,0 @@
-          lifecycle:
-            preStop:
-              # Keep serving while the Service stops sending traffic to this Pod.
-              sleep:
-                seconds: 5
@@ -286 +207 @@
-  replicas: 1
+  replicas: 3
@@ -305 +226 @@
-          image: "dockersamples/examplevotingapp_vote:before"
+          image: "dockersamples/examplevotingapp_vote:after"
@@ -391 +312 @@
-  instances: 1
+  instances: 3
@@ -394 +315 @@
-  enablePDB: false
+  enablePDB: true
@@ -506,8 +426,0 @@
-    # Testers can always reach the canary by sending "x-canary: true".
-    - matches:
-        - headers:
-            - name: x-canary
-              value: "true"
-      backendRefs:
-        - name: vote-canary
-          port: 80
@@ -521,4 +433,0 @@
-          weight: 90
-        - name: vote-canary
-          port: 80
-          weight: 10
```

</details>

**Installing dev into `vote-app`.** The first try failed, because the objects had been made with `kubectl apply`:

```
Error: unable to continue with install: ConfigMap "vote-config" in namespace "vote-app" exists and cannot be imported
```

They were adopted instead of deleted:

1. `pg_dump` of the old database.
2. `helm upgrade --install vote charts/voting-app -n vote-app -f envs/dev-values.yaml --take-ownership --force-conflicts --wait`
3. Dump restored into the new database: 7 votes for a and 3 for b, the same as before. The old `db` Deployment was deleted.
4. `clear-kubectl-ownership.py`, explained in step 4.

Through the Gateway, both pages answered 200 and a new vote reached Postgres (a went from 7 to 8).

Prod values were tested in a temporary namespace: 3 vote Pods, 3 of 3 database instances ready with two replicas
streaming, and a vote reached Postgres.

## 4. Upgrade and roll back

```bash
helm upgrade vote charts/voting-app -n vote-app -f envs/dev-values.yaml \
  --set poll.optionA=Samosa --set poll.optionB="Vada Pav" --wait
helm rollback vote -n vote-app --wait
```

```
$ helm history vote -n vote-app
REVISION  STATUS      CHART             DESCRIPTION
1         superseded  voting-app-0.1.0  Install complete
2         failed      voting-app-0.1.0  Upgrade "vote" failed: conflict occurred while applying object ...
3         superseded  voting-app-0.1.0  Rollback to 1
4         superseded  voting-app-0.1.0  Upgrade complete
5         deployed    voting-app-0.1.0  Rollback to 3
```

Revision 2 failed with `conflicts with "kubectl-client-side-apply"`. Helm 4 uses server-side apply, and kubectl was still
recorded as an owner of the adopted fields. `clear-kubectl-ownership.py` removes that record once, after which normal
upgrades work. A fresh install does not need it.

Only the vote Pods restarted, because only their template contains the hash of the poll options:

| | vote Pod | `checksum/config` | redis, result, worker |
|---|---|---|---|
| Before | `vote-9578c94cf-5dnp8` | `10eb047d…` | |
| After the upgrade | `vote-fbbf745db-l9kf9` | `5def9668…` | same Pods |
| After the rollback | `vote-9578c94cf-4pdkr` | `10eb047d…` | same Pods |

| Before | After the upgrade | After the rollback |
|---|---|---|
| ![before](screenshots/1-before-upgrade.png) | ![upgraded](screenshots/2-after-upgrade.png) | ![rolled back](screenshots/3-after-rollback.png) |

## 5. Kustomize podinfo

```
$ kubectl apply -k podinfo/overlays/dev && kubectl apply -k podinfo/overlays/prod
$ kubectl get deploy -A -l app.kubernetes.io/part-of=podinfo-demo
NAMESPACE      NAME      READY   UP-TO-DATE   AVAILABLE
podinfo-dev    podinfo   1/1     1            1
podinfo-prod   podinfo   3/3     3            3
```

The overlays also set a different message ("Hello from dev" and "Hello from prod"), and prod has a higher memory limit.

## 6. Values schema (stretch)

```
$ helm install bad charts/voting-app -n vote-app --set vote.replicas=50
Error: INSTALLATION FAILED: values don't meet the specifications of the schema(s) in the following chart(s):
voting-app:
- at '/vote/replicas': maximum: got 50, want 10
```

An empty `poll.optionA` and a misspelt key (`vote.replcias`) are rejected too.

## 7. Poll operator design (stretch)

`poll-crd.yaml` defines the kind and `poll-example.yaml` is one Poll. Both are applied. The API server stores the Poll,
fills in defaults and rejects `replicas: 50`, but nothing runs for it: that is the controller's job, which is not built.

```yaml
kind: Poll
metadata: {name: lunch, namespace: vote-app}
spec: {optionA: Samosa, optionB: Vada Pav, replicas: 1}
```

**What it creates.** For a Poll named `lunch`, in the same namespace:

| Object | Name | Purpose |
|---|---|---|
| ConfigMap | `lunch-vote-config` | The two options |
| Deployment, Service | `lunch-vote` | Vote page, with the config hash in its Pod template |
| Deployment, Service | `lunch-result` | Result page |
| Deployment | `lunch-worker` | Moves votes from redis to Postgres |
| Deployment, Service | `lunch-redis` | Queue |
| CloudNativePG Cluster | `lunch-db` | Votes |
| HTTPRoute | `lunch` | `lunch.localtest.me` and `lunch-result.localtest.me` on the shared Gateway |

The sample images always connect to hosts named `db` and `redis`, so two Polls in one namespace would clash. The images
would first need configurable host names. Until then the controller should accept one Poll per namespace and report
`Ready=False, reason=NamespaceInUse` on any other.

**Reconcile loop.** It runs when a Poll or an object it owns changes, and compares the whole state each time instead of
reacting to a particular event. Running it twice has the same result as running it once.

```
reconcile(namespace, name):
    poll = get Poll
    if not found: return                      # children are removed by garbage collection

    for obj in desired_objects(poll):         # pure function of poll.spec
        set ownerReference(obj -> poll)
        server-side apply obj                 # creates it, or corrects drift

    ready = database, Deployments and route are all ready
    update poll.status (Ready, url, observedGeneration = poll.generation)

    on API error: return the error            # retried with increasing delay
    # not ready yet: no polling, the watch on the children triggers the next run
```

**On change.** New options change the ConfigMap and the hash in the vote Pod template, so only the vote Pods restart. A new
`replicas` only scales vote. If someone edits or deletes a child by hand, the next run puts it back. Existing votes are
kept and count towards the new options, so renaming an option should be treated as a new Poll.

**On delete.** Owner references let Kubernetes delete every child, including the database and its votes. To keep the
results, add a finalizer: the controller exports the votes, then removes the finalizer, and only then does the Poll go.

**RBAC.** Its own ServiceAccount, with:

| API group | Resources | Verbs |
|---|---|---|
| `voting.example.com` | `polls` | get, list, watch |
| `voting.example.com` | `polls/status` | get, update, patch |
| `voting.example.com` | `polls/finalizers` | update |
| core | `configmaps`, `services` | get, list, watch, create, update, patch, delete |
| `apps` | `deployments` | same |
| `postgresql.cnpg.io` | `clusters` | same |
| `gateway.networking.k8s.io` | `httproutes` | same |
| `coordination.k8s.io` | `leases` (own namespace only) | get, create, update |
| `events.k8s.io` | `events` | create, patch |

The lease lets two controller replicas run with one active. It needs no access to Secrets, because the database Cluster
refers to its Secret by name.
