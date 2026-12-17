#!/usr/bin/env bash
# End-to-end check: casts one vote and confirms that it reaches Postgres.
# Override the addresses if the cluster is not on localhost, for example:
#   VOTE_URL=http://192.168.49.2:30080 RESULT_URL=http://192.168.49.2:30081 ./smoke-test.sh
set -euo pipefail

NS=vote-app
VOTE_URL=${VOTE_URL:-http://localhost:30080}
RESULT_URL=${RESULT_URL:-http://localhost:30081}

pass() { echo "PASS  $*"; }
fail() { echo "FAIL  $*" >&2; exit 1; }
count() { kubectl exec -n "$NS" deploy/db -- sh -c 'psql -U "$POSTGRES_USER" -tAc "select count(*) from votes"'; }

kubectl wait -n "$NS" --for=condition=Available deploy --all --timeout=180s >/dev/null || fail "Deployments are not available"
pass "all Deployments are available"

option_a=$(kubectl get configmap vote-config -n "$NS" -o jsonpath='{.data.OPTION_A}')
page=$(curl -fsS -m 10 "$VOTE_URL") || fail "vote page did not load from $VOTE_URL"
grep -qF -- "$option_a" <<<"$page" || fail "vote page does not show '$option_a' (restart vote after a config change)"
pass "vote page shows '$option_a'"

curl -fsS -m 10 -o /dev/null "$RESULT_URL" || fail "result page did not load from $RESULT_URL"
pass "result page loads"

# The worker creates the table shortly after it starts, so it can be missing right after "make up".
before=
for _ in $(seq 60); do
  before=$(count 2>/dev/null) && break
  sleep 1
done
[ -n "$before" ] || fail "the votes table did not appear within 60 seconds (check the worker log)"
curl -fsS -m 10 -o /dev/null -X POST -d vote=a "$VOTE_URL" || fail "voting returned an error"
for _ in $(seq 15); do
  after=$(count)
  if [ "$after" -gt "$before" ]; then
    pass "vote reached Postgres ($before -> $after rows)"
    exit 0
  fi
  sleep 1
done
fail "the vote did not reach Postgres within 15 seconds"
