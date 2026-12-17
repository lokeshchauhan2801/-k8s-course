# Acts on the current kubectl context.
NS := vote-app
# Default credentials documented by the sample app; its images have them built in.
DB_USER ?= postgres
DB_PASSWORD ?= postgres

.PHONY: up down status test

up:
	kubectl apply -f 00-namespace.yaml
	@kubectl create secret generic db-credentials -n $(NS) \
	  --from-literal=POSTGRES_USER='$(DB_USER)' \
	  --from-literal=POSTGRES_PASSWORD='$(DB_PASSWORD)' \
	  --dry-run=client -o yaml | kubectl apply -f -
	kubectl apply -R -f .
	kubectl wait -n $(NS) --for=condition=Available deploy --all --timeout=300s

status:
	kubectl get all -n $(NS)

test:
	./smoke-test.sh

down:
	kubectl delete namespace $(NS) --ignore-not-found
