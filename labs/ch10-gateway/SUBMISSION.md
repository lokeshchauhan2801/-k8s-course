# Lab 10: One front door for the voting app

Cluster: minikube, single node, Kubernetes v1.37.0, Envoy Gateway v1.10.1, cert-manager v1.21.3.
Built on the Lab 7 app, because the Chapter 9 lab was not done yet. The database still uses an `emptyDir`.

## Setup

```bash
kubectl apply --server-side -f https://github.com/envoyproxy/gateway/releases/download/v1.10.1/install.yaml
kubectl apply -f gateway.yaml -f vote-canary.yaml -f vote-service.yaml -f result-service.yaml -f routes.yaml

# Reach the Gateway from this machine
SVC=$(kubectl get svc -n envoy-gateway-system -l gateway.envoyproxy.io/owning-gateway-name=web -o name)
kubectl port-forward -n envoy-gateway-system $SVC 8888:80 8443:443
```

On a new cluster, first apply `namespace.yaml`, create the `db-credentials` Secret (see `db-secret.example.yaml`) and
apply the other manifests in this folder.

## 1. Gateway

```
$ kubectl get gateway web -n vote-app
NAME   CLASS   ADDRESS        PROGRAMMED   AGE
web    eg      10.98.85.228   True         21s
```

By default Envoy Gateway creates a LoadBalancer Service, which gets no address on this cluster. The `EnvoyProxy`
object in `gateway.yaml` switches it to ClusterIP.

## 2. Routing by hostname

| Request | Response |
|---|---|
| `curl -H "Host: vote.localtest.me" localhost:8888` | 200, "Chai vs Cold Coffee!" |
| `curl -H "Host: result.localtest.me" localhost:8888` | 200, "Cats vs Dogs -- Result" |
| `curl -H "Host: x.example.com" localhost:8888` | 404, no route matches |

```
$ kubectl get svc -n vote-app
NAME          TYPE        CLUSTER-IP       EXTERNAL-IP   PORT(S)
db            ClusterIP   10.107.216.2     <none>        5432/TCP
redis         ClusterIP   10.111.184.36    <none>        6379/TCP
result        ClusterIP   10.104.49.115    <none>        80/TCP
vote          ClusterIP   10.105.45.235    <none>        80/TCP
vote-canary   ClusterIP   10.105.230.155   <none>        80/TCP
```

## 3. Path route

`curl -H "Host: vote.localtest.me" localhost:8888/results` returned "Cats vs Dogs -- Result".

This was checked with curl only. The result page loads its scripts and live data from `/`, which on this hostname goes to
vote, so it is unlikely to work fully in a browser at `/results`. Use `result.localtest.me` there.

## 4. Canary

50 requests at each weight, counted by the Pod name printed on the page:

| Weight (stable / canary) | Stable | Canary |
|---|---|---|
| 90 / 10 | 46 | 4 |
| 50 / 50 | 24 | 26 |
| 0 / 100 | 0 | 50 |
| Header `x-canary: true`, at 90 / 10 | 0 | 50 |

`routes.yaml` and the cluster were then set back to 90/10. The `before` and `after` images are identical on Docker Hub,
so only the Pod name shows which version answered.

## 5. TLS

The first certificate was made with `openssl` outside the repository and loaded with `kubectl create secret tls web-tls`.

```
$ curl -k https://vote.localtest.me:8443        # returned the vote page
SSL connection using TLSv1.3
subject: CN=*.localtest.me
```

Without `-k`, curl rejects it as self-signed, as expected. No private key is in the repository, and `.gitignore` now
covers `*.key` and `*.pem`.

## 6. cert-manager (stretch)

Installed from the v1.21.3 release YAML with `--enable-gateway-api` added to the controller arguments. The manual Secret was
deleted, `stretch/cluster-issuer.yaml` applied, and the Gateway annotated with `cert-manager.io/cluster-issuer: selfsigned`.

```
$ kubectl get certificate -n vote-app
NAME      READY   SECRET    AGE
web-tls   True    web-tls   2m23s
```

The certificate served on port 8443 has the same serial number as the one in the new Secret, so the Gateway is using it.

## 7. Rate limit (stretch)

With `stretch/rate-limit.yaml` applied, 20 requests in a row to vote:

```
200 200 200 200 200 200 200 200 200 200 429 429 429 429 429 429 429 429 429 429
```

The result route still answered 200. The policy was removed afterwards so that the app stays usable.
