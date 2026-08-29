ENV ?= int
TAG ?=

.PHONY: sync render-all render lint test deploy helm-lint

sync:
	@test -n "$(TAG)" || (echo "TAG is required" >&2; exit 1)
	go run ./tools/sync --env $(ENV) --image-tag $(TAG) $(ARGS)

render-all:
	@test -n "$(TAG)" || (echo "TAG is required" >&2; exit 1)
	@for env in int stg prd; do \
		$(MAKE) sync ENV=$$env TAG=$(TAG); \
	done

render:
	@helm template blume-mcp deploy/chart -f deploy/env/$(ENV).yaml -f deploy/generated/$(ENV).yaml

deploy: render
	@echo "Deploying to $(ENV)..."
	@helm upgrade --install blume-mcp deploy/chart -f deploy/env/$(ENV).yaml -f deploy/generated/$(ENV).yaml

helm-lint:
	@helm lint deploy/chart

lint:
	@gofmt -d ./tools/
	@go vet ./tools/...

test:
	@go test -race ./tools/...
