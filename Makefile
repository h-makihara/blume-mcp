ENV ?= int
TAG ?=

.PHONY: sync render render-all lint test deploy helm-test render-local

sync:
	@test -n "$(TAG)" || (echo "TAG is required" >&2; exit 1)
	@mkdir deploy/.sync.$(ENV).lock 2>/dev/null || (echo "Error: Another sync is running for $(ENV)." >&2; exit 1)
	@trap 'rm -rf deploy/.sync.$(ENV).lock' EXIT; \
	go run ./tools/sync --env $(ENV) --image-tag $(TAG) $(ARGS)

render-all:
	@test -n "$(TAG)" || (echo "TAG is required" >&2; exit 1)
	@set -e; \
	for env in int stg prd; do \
		$(MAKE) sync ENV=$$env TAG=$(TAG); \
	done

render:
	@helm template blume-mcp deploy/chart -f deploy/env/$(ENV).yaml -f deploy/generated/$(ENV).yaml

# render-local: safe local-only rendering (no cluster access)
render-local:
	@echo "Rendering for $(ENV) environment..."
	@$(MAKE) render ENV=$(ENV)

# helm-test: validate chart and assert rendering across environments
helm-test:
	@echo "Running Helm lint..."
	@helm lint deploy/chart
	@echo "Rendering int with generated values..."
	@helm template blume-mcp deploy/chart -f deploy/env/int.yaml -f deploy/generated/int.yaml > /dev/null
	@echo "Asserting render for stg with generated values..."
	@helm template blume-mcp deploy/chart -f deploy/env/stg.yaml -f deploy/generated/stg.yaml > /dev/null
	@echo "Asserting render for prd with generated values..."
	@helm template blume-mcp deploy/chart -f deploy/env/prd.yaml -f deploy/generated/prd.yaml > /dev/null
	@echo "Helm tests passed."

# test: Go tests + Helm lint + Helm assertions
test: lint go-test helm-test

go-test:
	@echo "Running Go tests..."
	@go test -race ./tools/...

lint:
	@test -z "$$(gofmt -l ./tools/)" || (gofmt -d ./tools/; exit 1)
	@go vet ./tools/...

# deploy: CI-only target. Requires CI=1 to prevent accidental local cluster changes.
# Sync, test, and render are executed sequentially to prevent race conditions.
deploy:
	@[ "$(CI)" = "1" ] || (echo "Error: 'deploy' is CI-only. Use 'make render-local' for local rendering." >&2; exit 1)
	@echo "Starting deploy for $(ENV) environment..."
	@echo "Step 1/4: Running tests..."
	@$(MAKE) test
	@echo "Step 2/4: Syncing generated values..."
	@$(MAKE) sync ENV=$(ENV) TAG=$(TAG)
	@echo "Step 3/4: Validating Helm chart..."
	@helm template blume-mcp deploy/chart -f deploy/env/$(ENV).yaml -f deploy/generated/$(ENV).yaml --dry-run > /dev/null
	@echo "Step 4/4: Upgrading release..."
	@if [ -z "$$(grep -E '^namespaceCreate: true' deploy/env/$(ENV).yaml 2>/dev/null)" ]; then \
		HELM_EXTRA=""; \
	else \
		HELM_EXTRA="--create-namespace"; \
	fi; \
	helm upgrade --install blume-mcp deploy/chart \
		-f deploy/env/$(ENV).yaml \
		-f deploy/generated/$(ENV).yaml \
		--namespace blume-mcp-$(ENV) \
		$$HELM_EXTRA \
		--atomic \
		--wait
	@echo "Deploy complete for $(ENV) environment."
