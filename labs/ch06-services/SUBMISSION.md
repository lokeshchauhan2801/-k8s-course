# Lab 6: Connect the voting app

Cluster: minikube (192.168.49.2), not kind. NodePorts answer on the minikube IP, not on localhost:
vote is at http://192.168.49.2:30080 and result at http://192.168.49.2:30081.

## 1. ClusterIP Services for redis and db

```
$ kubectl get endpointslices -n vote-app
NAME           ADDRESSTYPE   PORTS   ENDPOINTS
db-ckfkg       IPv4          5432    10.244.0.13
redis-h4mlc    IPv4          6379    10.244.0.12
result-6wg6d   IPv4          80      10.244.0.10
vote-l77n2     IPv4          80      10.244.0.23,10.244.0.22,10.244.0.21

$ kubectl logs -n vote-app deploy/worker --tail=4
Waiting for db
Connected to db
Found redis at 10.111.184.36
Connecting to redis
```

## 2. NodePorts

Both pages returned HTTP 200 on the minikube IP. `localhost:30080` and `localhost:30081` did not connect.

## 3. Votes flowing through

Votes were cast with `curl -X POST -d vote=a 192.168.49.2:30080` (and `vote=b`).

```
$ kubectl logs -n vote-app deploy/worker
Processing vote for 'a' by '4e87c64409aa71d'
Processing vote for 'a' by 'dbaea8049833a25'
Processing vote for 'a' by 'bd24454c2c5f871'
Processing vote for 'b' by 'b3e989a27acdd27'
Processing vote for 'b' by '7fc8b4da40297dd'
```

The result page, taken after one more vote in step 4 (4 cats, 2 dogs):

![Result page](result-page.png)

## 4. Broken selector

Changed the redis Service selector to `app: redis-cache` and applied it.

| Command | What it showed |
|---|---|
| `curl -X POST -d vote=a 192.168.49.2:30080` | HTTP 500 |
| `kubectl logs -l app=vote` | `Error 111 connecting to redis:6379. Connection refused.` |
| `socket.gethostbyname("redis")` in a vote Pod | `10.111.184.36`, so DNS still works |
| `kubectl get pods -l app=redis --show-labels` | Pod is 1/1 Running with label `app=redis` |
| `kubectl get endpointslices -l kubernetes.io/service-name=redis` | Endpoints `<unset>` |
| `kubectl describe svc redis` | `Selector: app=redis-cache`, `Endpoints:` empty |

The selector matched no Pod. After re-applying `redis-service.yaml` the endpoint `10.244.0.12` returned, the next vote
gave HTTP 200 and the worker processed it.

In Lab 4 the error was a name resolution failure (no Service). Here the name resolves but the connection is refused
(Service with no endpoints).

## 5. DNS from inside the cluster

```
$ nslookup redis
Name:    redis.vote-app.svc.cluster.local
Address: 10.111.184.36

$ nslookup db.vote-app
** server can't find db.vote-app: NXDOMAIN
$ nslookup db.vote-app.svc.cluster.local
Name:    db.vote-app.svc.cluster.local
Address: 10.107.216.2

$ nslookup kubernetes.default
** server can't find kubernetes.default: NXDOMAIN
$ nslookup kubernetes.default.svc.cluster.local
Name:    kubernetes.default.svc.cluster.local
Address: 10.96.0.1
```

BusyBox 1.36 `nslookup` did not apply the search domains to names containing a dot. The names themselves are valid: from
the same Pod, `ping` resolved `db.vote-app` to 10.107.216.2 and `kubernetes.default` to 10.96.0.1.

## 6. LoadBalancer (stretch)

`cloud-provider-kind` is for kind clusters, so the minikube MetalLB addon was used with the pool 192.168.49.240-245.

```
$ kubectl get svc result -n vote-app
NAME     TYPE           CLUSTER-IP      EXTERNAL-IP      PORT(S)        AGE
result   LoadBalancer   10.104.49.115   192.168.49.240   80:30081/TCP   3m6s
```

`curl http://192.168.49.240` returned HTTP 200 and the "Cats vs Dogs -- Result" page.
MetalLB was then disabled and `result` set back to NodePort.

## 7. Traffic spread across 4 vote Pods (stretch)

20 requests to `http://vote` from a busybox Pod:

| Pod | Responses |
|---|---|
| vote-84f49968d6-4ml6s | 11 |
| vote-84f49968d6-l4xtq | 5 |
| vote-84f49968d6-lxpn8 | 3 |
| vote-84f49968d6-dk7td | 1 |

The spread is random per connection, so it is uneven over 20 calls. `vote` was scaled back to 3 afterwards.
