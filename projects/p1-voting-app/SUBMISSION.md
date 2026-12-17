# Project 1: evidence

Tested on new single-node kind clusters (kind v0.33.0, Kubernetes v1.37.0), created only for this test and named
`p1-test` instead of `k8s-course`.

## 1. Manifests

`kubectl apply -f projects/p1-voting-app -R --dry-run=server` exited with 0 and no errors. On an empty cluster, apply
`00-namespace.yaml` first: a server dry run does not really create the namespace, so the other objects would be rejected.

## 2. Fresh cluster

Both pages returned HTTP 200 after following the README's Run steps.

```
$ kubectl get all -n vote-app
NAME                           READY   STATUS      RESTARTS   AGE
pod/db-7fdc5fff6f-gcnqq        1/1     Running     0          100s
pod/heartbeat-29958396-kh77w   0/1     Completed   0          57s
pod/redis-86d6c7d78f-n4mgg     1/1     Running     0          100s
pod/result-7c9c6ccfd6-fc9p8    1/1     Running     0          100s
pod/vote-586894bb94-4jz6v      1/1     Running     0          100s
pod/vote-586894bb94-8lbhc      1/1     Running     0          100s
pod/vote-586894bb94-gxmcl      1/1     Running     0          100s
pod/worker-6bb49dc6cf-tpsjc    1/1     Running     0          100s

NAME             TYPE        CLUSTER-IP      EXTERNAL-IP   PORT(S)        AGE
service/db       ClusterIP   10.96.24.175    <none>        5432/TCP       100s
service/redis    ClusterIP   10.96.198.221   <none>        6379/TCP       100s
service/result   NodePort    10.96.15.146    <none>        80:30081/TCP   100s
service/vote     NodePort    10.96.90.143    <none>        80:30080/TCP   100s

NAME                     READY   UP-TO-DATE   AVAILABLE   AGE
deployment.apps/db       1/1     1            1           100s
deployment.apps/redis    1/1     1            1           100s
deployment.apps/result   1/1     1            1           100s
deployment.apps/vote     3/3     3            3           100s
deployment.apps/worker   1/1     1            1           100s

NAME                                DESIRED   CURRENT   READY   AGE
replicaset.apps/db-7fdc5fff6f       1         1         1       100s
replicaset.apps/redis-86d6c7d78f    1         1         1       100s
replicaset.apps/result-7c9c6ccfd6   1         1         1       100s
replicaset.apps/vote-586894bb94     3         3         3       100s
replicaset.apps/worker-6bb49dc6cf   1         1         1       100s

NAME                      SCHEDULE       TIMEZONE   SUSPEND   ACTIVE   LAST SCHEDULE   AGE
cronjob.batch/db-backup   */10 * * * *   <none>     False     0        <none>          100s
cronjob.batch/heartbeat   * * * * *      <none>     False     0        57s             100s

NAME                           STATUS     COMPLETIONS   DURATION   AGE
job.batch/heartbeat-29958396   Complete   1/1           7s         57s
```

The worker's init container logged `waiting for db` until Postgres was ready.

## 3. End to end

Four votes were cast with `curl -X POST -d vote=a localhost:30080` (and `vote=b`), not by clicking in a browser.

```
$ kubectl exec -n vote-app deploy/db -- psql -U postgres -c 'select vote, count(*) from votes group by vote;'
 vote | count
------+-------
 a    |     3
 b    |     1
```

![Result page: 75% to 25%, 4 votes](evidence/result-page.png)

## 4. Change, roll out, roll back

Poll before and after changing the ConfigMap:

![Tea vs Coffee](evidence/vote-tea-coffee.png)
![Chai vs Filter Coffee](evidence/vote-chai-filter-coffee.png)

History after releasing `vote:after`, then after `kubectl rollout undo`:

```
REVISION  CHANGE-CAUSE
1         vote:before - initial release
2         poll changed to Chai / Filter Coffee
3         vote:after - release the after version

REVISION  CHANGE-CAUSE
1         vote:before - initial release
3         vote:after - release the after version
4         poll changed to Chai / Filter Coffee
```

`kubectl get rs -l app=vote -o wide` (columns trimmed):

```
NAME              BEFORE UNDO   AFTER UNDO   IMAGE
vote-586894bb94   0             0            dockersamples/examplevotingapp_vote:before
vote-79749c8664   0             3            dockersamples/examplevotingapp_vote:before
vote-5897989c57   3             0            dockersamples/examplevotingapp_vote:after
```

The two tags are the same image on Docker Hub, so only the Pod name at the bottom of the page differs:

![vote:after released](evidence/vote-after-release.png)
![Rolled back](evidence/vote-after-rollback.png)

A loop requested the vote page throughout all three rollouts: 6273 succeeded, 0 failed.

## 5. README

See [README.md](README.md). A peer has not yet followed it on their own cluster.

## 6. Tear down

```
$ kubectl delete namespace vote-app
namespace "vote-app" deleted
$ kubectl get all -A | grep vote
(no output)
```

## 7. Makefile and smoke test (stretch)

`make up && make test && make down` on another new cluster exited with 0:

```
PASS  all Deployments are available
PASS  vote page shows 'Tea'
PASS  result page loads
PASS  vote reached Postgres (0 -> 1 rows)
```

An earlier run failed because the worker had not created the `votes` table yet. The script now waits for it.

## 8. Requests, limits and backup (stretch)

```
$ kubectl describe node
  Namespace   Name                      CPU Requests  CPU Limits  Memory Requests  Memory Limits
  vote-app    db-7fdc5fff6f-gcnqq       100m (2%)     500m (12%)  128Mi (0%)       256Mi (1%)
  vote-app    redis-86d6c7d78f-n4mgg    50m (1%)      250m (6%)   32Mi (0%)        128Mi (0%)
  vote-app    result-7c9c6ccfd6-fc9p8   50m (1%)      500m (12%)  128Mi (0%)       256Mi (1%)
  vote-app    vote-79749c8664-58q4l     50m (1%)      500m (12%)  128Mi (0%)       256Mi (1%)
  vote-app    vote-79749c8664-gqkkn     50m (1%)      500m (12%)  128Mi (0%)       256Mi (1%)
  vote-app    vote-79749c8664-rtr2p     50m (1%)      500m (12%)  128Mi (0%)       256Mi (1%)
  vote-app    worker-6bb49dc6cf-tpsjc   50m (1%)      500m (12%)  128Mi (0%)       256Mi (1%)

$ kubectl logs -n vote-app job/db-backup-29958400
dump: /backup/votes-20261217T104001Z.sql (1304 bytes)
rows in votes: 4
```
