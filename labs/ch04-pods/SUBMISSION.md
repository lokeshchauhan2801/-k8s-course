# Lab 4: Run and debug Pods

Cluster: minikube, single node, Kubernetes v1.37.0.
Local port 8080 was already in use, so the port-forward used 8081.

## 1. vote Pod

`kubectl port-forward -n vote-app pod/vote 8081:80`, then `GET /` returned 200 ("Cats vs Dogs!").

```
$ kubectl get pod vote -n vote-app -o wide
NAME   READY   STATUS    RESTARTS   AGE   IP           NODE       NOMINATED NODE   READINESS GATES
vote   1/1     Running   0          58s   10.244.0.3   minikube   <none>           <none>
```

## 2. The error when voting

Voting (`POST /`) returned 500. From `kubectl logs vote -n vote-app`:

```
redis.exceptions.ConnectionError: Error -3 connecting to redis:6379. Temporary failure in name resolution.
```

`redis` cannot be resolved because no Service with that name exists in the namespace, so cluster DNS has no record for it.

## 3. Init container blocking

```
$ kubectl get pod worker -n vote-app
NAME     READY   STATUS     RESTARTS   AGE
worker   0/1     Init:0/1   0          55s

$ kubectl logs worker -n vote-app -c wait-for-db --tail=4
nc: bad address 'db'
waiting for db
nc: bad address 'db'
waiting for db
```

## 4. Native sidecar

```
$ kubectl get pod podinfo -n vote-app
NAME      READY   STATUS    RESTARTS   AGE
podinfo   2/2     Running   0          56s

$ kubectl logs podinfo -n vote-app -c traffic --timestamps --tail=8
2026-12-17T09:19:34.106722892Z {
2026-12-17T09:19:34.106757379Z   "commit": "fb3b01be30a3f353b221365cd3b4f9484a0885ea",
2026-12-17T09:19:34.106764680Z   "version": "6.9.0"
2026-12-17T09:19:34.107037364Z }
2026-12-17T09:19:39.110096498Z {
2026-12-17T09:19:39.110125702Z   "commit": "fb3b01be30a3f353b221365cd3b4f9484a0885ea",
2026-12-17T09:19:39.110131346Z   "version": "6.9.0"
2026-12-17T09:19:39.111259724Z }
```

## 5. Ephemeral debug container

Run with `kubectl debug vote -n vote-app --image=busybox:1.36 --target=vote -c debugger -- sh -c '...'`
(the two commands were passed in directly instead of typed at an interactive prompt).

```
$ wget -qO- localhost:80 | head
<!DOCTYPE html>
<html>
  <head>
    <meta charset="utf-8">
    <title>Cats vs Dogs!</title>
    ...

$ nslookup redis
Server:    10.96.0.10
Address:   10.96.0.10:53
** server can't find redis.vote-app.svc.cluster.local: NXDOMAIN
(also NXDOMAIN for the other search domains)

$ kubectl get pod vote -n vote-app -o jsonpath='{.spec.ephemeralContainers[*].name}'
debugger
```

## 6. CrashLoopBackOff (stretch)

Start and finish times were polled from `.status.containerStatuses[0]`, because repeated
events are merged and do not keep every timestamp. All times are UTC. The container runs for about 1 s.

| Restart | Previous run ended | Restarted at | Gap |
|---|---|---|---|
| 2 | 09:19:16 | 09:19:30 | 14 s |
| 3 | 09:19:31 | 09:19:54 | 23 s |
| 4 | 09:19:55 | 09:20:42 | 47 s |
| 5 | 09:20:43 | 09:22:13 | 90 s |
| 6 | 09:22:14 | 09:24:55 | 161 s |

Restart 1 (09:19:15) happened before recording started, so its gap was not measured.

The delay roughly doubles each time (10, 20, 40, 80, 160 s plus a few seconds of overhead) and is capped at 5 minutes by default.

## 7. Shared network namespace (stretch)

```
$ kubectl exec podinfo -n vote-app -c traffic -- wget -qO- localhost:9898/version
{
  "commit": "fb3b01be30a3f353b221365cd3b4f9484a0885ea",
  "version": "6.9.0"
}
$ kubectl exec podinfo -n vote-app -c traffic -- hostname -i
10.244.0.4
$ kubectl exec podinfo -n vote-app -c podinfo -- hostname -i
10.244.0.4
```

Containers in a Pod share the network namespace (IP, ports, localhost), the hostname, IPC and any volumes they both mount.
They do not share their root filesystem, their process list (unless `shareProcessNamespace: true`) or their own resource limits.
