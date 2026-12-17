# Lab 5: Deploy, roll out and roll back

Cluster: minikube, single node, Kubernetes v1.37.0. All times are UTC.

## 1. Five Deployments

```
$ kubectl get deploy -n vote-app
NAME     READY   UP-TO-DATE   AVAILABLE   AGE
db       1/1     1            1           76s
redis    1/1     1            1           76s
result   1/1     1            1           77s
vote     3/3     3            3           77s
worker   1/1     1            1           77s
```

## 2. Self-healing

Deleted `vote-84f49968d6-2txrl` and `vote-84f49968d6-ggfgq` together. Extract from `kubectl get pods -w --output-watch-events`:

```
EVENT      NAME                    READY   STATUS              AGE
MODIFIED   vote-84f49968d6-2txrl   1/1     Terminating         86s
ADDED      vote-84f49968d6-n5m7w   0/1     Pending             0s
MODIFIED   vote-84f49968d6-ggfgq   1/1     Terminating         86s
ADDED      vote-84f49968d6-rtc4s   0/1     Pending             0s
MODIFIED   vote-84f49968d6-n5m7w   1/1     Running             2s
MODIFIED   vote-84f49968d6-rtc4s   1/1     Running             3s
```

Both replacements were Ready within about 3 seconds.

## 3. Rollout and rollback

Changed the image and change-cause in `vote-deployment.yaml`, applied it, then ran `kubectl rollout undo deploy/vote`.

```
$ kubectl rollout history deploy/vote -n vote-app      # before the undo
REVISION  CHANGE-CAUSE
1         vote:before - initial release
2         vote:after - release the after version

$ kubectl get rs -n vote-app -l app=vote -o wide       # before the undo (columns trimmed)
NAME              DESIRED   CURRENT   READY   IMAGES
vote-5fc859757c   3         3         3       dockersamples/examplevotingapp_vote:after
vote-84f49968d6   0         0         0       dockersamples/examplevotingapp_vote:before

$ kubectl get rs -n vote-app -l app=vote -o wide       # after the undo (columns trimmed)
NAME              DESIRED   CURRENT   READY   IMAGES
vote-5fc859757c   0         0         0       dockersamples/examplevotingapp_vote:after
vote-84f49968d6   3         3         3       dockersamples/examplevotingapp_vote:before

$ kubectl rollout history deploy/vote -n vote-app      # after the undo
REVISION  CHANGE-CAUSE
2         vote:after - release the after version
3         vote:before - initial release
```

Revision 1 became revision 3 because the undo reused its ReplicaSet.
`vote-deployment.yaml` was then set back to `:before` so the file matches the cluster.

On Docker Hub, `vote:before` and `vote:after` currently have the same digest, so the page looks the same in both versions.

## 4. Heartbeat CronJob

```
$ kubectl get jobs -n vote-app
NAME                 STATUS     COMPLETIONS   DURATION   AGE
heartbeat-29958331   Complete   1/1           4s         2m35s
heartbeat-29958332   Complete   1/1           3s         95s
heartbeat-29958333   Complete   1/1           3s         35s

$ kubectl logs -n vote-app job/heartbeat-29958329
heartbeat 2026-12-17T09:29:00Z
```

## 5. Failed requests during a rollout (stretch)

Method: a temporary copy of the Deployment with a Service, and one busybox Pod calling it in a loop for 30 s
(`wget -T 1`) during a before-to-after rollout. Three runs per setting.

| Setting | Failed requests (runs 1 / 2 / 3) | Successful requests | Lowest ready Pods |
|---|---|---|---|
| maxSurge 1, maxUnavailable 0 | 10 / 27 / 27 | 3110 / 4006 / 4260 | 3 of 3 |
| maxSurge 0, maxUnavailable 2 | 50 / 60 / 7 | 3918 / 4025 / 4009 | 1 of 3 |

With `maxUnavailable: 0` a new Pod must be Ready before an old one is removed, so capacity never dropped below 3.
With `maxUnavailable: 2, maxSurge: 0` two Pods stop at once, leaving a single Pod to serve everything. It failed more
requests on average (39 against 21), but the runs vary a lot. Neither setting reached zero failures. The likely cause is
that a terminating Pod stops listening slightly before the Service stops sending it traffic; a short `preStop` sleep is
the usual remedy, not tested here. At higher load the loss of capacity in the second setting would matter much more.

## 6. DaemonSet and taints (stretch)

The expected 3 Pods, then 2, was **not** reproduced: this cluster has one node, and a temporary 3-node cluster failed to
start because the host limit `fs.inotify.max_user_instances` is 128. The same behaviour was shown on the single node by
temporarily adding the taint `node-role.kubernetes.io/control-plane:NoSchedule`.

```
# with the toleration
NAME               READY   STATUS    RESTARTS   AGE   IP            NODE
node-hello-dqxzj   1/1     Running   0          6s    10.244.0.82   minikube

# toleration removed and re-applied
No resources found in vote-app namespace.
```

Result: 1 Pod, then 0. The taint was removed afterwards and the version with the toleration re-applied.
