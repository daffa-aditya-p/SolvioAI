GO := $(shell if [ -x /home/antigravity/.local/go1.26.12/bin/go ]; then echo /home/antigravity/.local/go1.26.12/bin/go; else echo go; fi)

.PHONY: build test race vet docker-build e2e

build:
	$(GO) build ./...
	@if [ -d cmd/agent ]; then mkdir -p bin && $(GO) build -o bin/solvio-agent ./cmd/agent; fi

test:
	$(GO) test -v -count=1 ./...

race:
	$(GO) test -race -count=1 ./...

vet:
	$(GO) vet ./...

docker-build:
	docker build -t solvio-agent:local .

e2e:
	node --test tests/e2e/*.test.mjs
