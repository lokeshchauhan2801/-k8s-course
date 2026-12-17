# Lab 7: Configure the voting app

Cluster: minikube (192.168.49.2), so pages are at http://192.168.49.2:30080 and :30081 instead of localhost.

## 1. Poll options from a ConfigMap

With `envFrom: vote-config`, the vote page title became "Tea vs Coffee!" and the buttons showed Tea and Coffee.
The result page still says Cats and Dogs because those labels are hardcoded in the result image.

## 2. Changing the options

`env | grep OPTION` in each vote Pod after the ConfigMap was changed to Chai / Filter Coffee:

```
# before the restart: still the old values
vote-b8c6456d-6nfws:   OPTION_A=Tea OPTION_B=Coffee
vote-b8c6456d-lmwth:   OPTION_A=Tea OPTION_B=Coffee
vote-b8c6456d-wvxtg:   OPTION_A=Tea OPTION_B=Coffee

# after kubectl rollout restart deploy/vote
vote-687848698-59thk:  OPTION_A=Chai OPTION_B=Filter Coffee
vote-687848698-nhwzb:  OPTION_A=Chai OPTION_B=Filter Coffee
vote-687848698-xp5xl:  OPTION_A=Chai OPTION_B=Filter Coffee
```

## 3. Database credentials in a Secret

```
$ grep -rin password labs/ch07-config/*deployment*.yaml
db-deployment.yaml:32:            - name: POSTGRES_PASSWORD
db-deployment.yaml:36:                  key: POSTGRES_PASSWORD
```

Both lines belong to the `secretKeyRef` entry. After the change, three votes were processed by the worker and stored
(2 for a, 1 for b). Earlier votes were lost because the db Pod was replaced and its volume is an `emptyDir`.

## 4. Secrets kept out of Git

Only `db-secret.example.yaml` is committed. `git check-ignore` confirms that `db-secret.yaml` is ignored.
Do not apply the example file: it has the real Secret's name and would overwrite it with placeholders.

## 5. ConfigMap mounted as a file

The ConfigMap was changed at 10:25:43 UTC. The Pod had 0 restarts.

```
10:26:07 old message: hello from the first version
10:26:12 old message: hello from the first version
10:26:17 new message: changed without a restart
```

## 6. Rollout from a config change (stretch)

`./apply-config.sh` writes the sha256 of `vote-config.yaml` into `checksum/config` and applies both files.

- Run with no change: `deployment.apps/vote unchanged`, no rollout.
- Run after changing OPTION_B to Cold Coffee: ReplicaSet `vote-6f79d667d4` was replaced by `vote-66487588c5`, and the
  page title became "Chai vs Cold Coffee!" with no manual restart.

## 7. Encryption at rest (stretch)

The key was generated on the node in `/var/lib/minikube/certs/encryption-config.yaml` (mode 600) and is not in Git;
`encryption-config.example.yaml` shows the format. It was enabled with:

```
minikube start --extra-config=apiserver.encryption-provider-config=/var/lib/minikube/certs/encryption-config.yaml
kubectl get secrets -A -o json | kubectl replace -f -
```

Start of the value read with `etcdctl get /registry/secrets/vote-app/db-credentials`:

```
before: k8s^@ ... Secret ... db-credentials ... POSTGRES_PASSWORD ... postgres
after:  k8s:enc:aescbc:v1:key1: (unreadable bytes)
```

`kubectl get secret` still returns the value, because the API server decrypts it for authorised users.
The setting was still active after `minikube stop` and `minikube start`.
