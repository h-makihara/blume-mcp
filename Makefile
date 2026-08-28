.PHONY: sync render-all lint test

sync:
	@go run ./tools/sync --env $(ENV) $(ARGS)

render-all:
	@for env in int stg prd; do \
		ENV=$$env go run ./tools/sync --env $$env --base-domain mcp.example.com --registry registry.example.com/blume-mcp --image-tag latest; \
	done

lint:
	@gofmt -d ./tools/
	@go vet ./tools/...

test:
	@go test -race ./tools/...
