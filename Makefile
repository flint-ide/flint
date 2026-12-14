# Task (https://taskfile.dev) runs Taskfile.yml: go install github.com/go-task/task/v3/cmd/task@v3.40.1
TASK    ?= $(shell go env GOPATH)/bin/task
export GOPROXY ?= https://proxy.golang.org,direct

PG_PORT ?= 55432
CH_HTTP_PORT ?= 58123

.PHONY: build headless docs vuln test test-go test-headless test-ui test-integration test-db-up test-db-down install lint vet-windows

build: ## Build build/bin/flint.app
	$(TASK) package

VERSION ?= dev

headless: ## build/bin/flint-headless: no window, static, no cgo (Linux; see site/how-to/run-flint-headless.md)
	CGO_ENABLED=0 go build -tags headless -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o build/bin/flint-headless .

test: test-go test-ui ## Unit tests (Go + the native UI kit)

test-go:
	go test ./internal/... -race -cover

test-ui: ## The native window's own module (nativeui/go.mod)
	cd nativeui && go test -race ./...

test-headless: ## The headless build's tests: the root package and the daemon's packages, no cgo, so no -race
	CGO_ENABLED=0 go test -tags headless . ./internal/console/ ./internal/daemon/ ./internal/cli/...

test-db-up: ## Throwaway Postgres + ClickHouse for integration tests
	docker run -d --rm --name flint-test-pg -e POSTGRES_PASSWORD=flint-test -p $(PG_PORT):5432 postgres:16-alpine
	docker run -d --rm --name flint-test-ch -e CLICKHOUSE_USER=flint -e CLICKHOUSE_PASSWORD=flint-test \
		-p $(CH_HTTP_PORT):8123 clickhouse/clickhouse-server:24.8-alpine

test-db-down:
	docker rm -f flint-test-pg flint-test-ch

test-integration: ## Requires `make test-db-up`
	FLINT_TEST_PG=localhost:$(PG_PORT) FLINT_TEST_CH_HTTP=localhost:$(CH_HTTP_PORT) \
		go test -tags integration -count=1 ./internal/db/

lint:
	go vet ./...
	cd nativeui && go vet ./...
	gofmt -l . | (! grep .)

vet-windows: ## Check that Flint compiles for Windows (amd64 and arm64) and every package is classified
	for arch in amd64 arm64; do \
		GOOS=windows GOARCH=$$arch go vet ./... && \
		GOOS=windows GOARCH=$$arch CGO_ENABLED=0 go build -o /dev/null . && \
		GOOS=windows GOARCH=$$arch CGO_ENABLED=0 go build -o /dev/null ./cmd/flint-console || exit 1; \
	done
	scripts/windows-packages.sh check

docs: ## Build the user docs into _site/ and preview them at http://localhost:8090
	go run ./cmd/docsite -serve :8090

vuln: ## Known vulnerabilities in Go dependencies
	go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...
	cd nativeui && go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...

install: build ## Copy to /Applications and add a `flint` command to ~/.local/bin
	rm -rf /Applications/flint.app && cp -R build/bin/flint.app /Applications/
	mkdir -p $(HOME)/.local/bin
	install -m 755 scripts/flint $(HOME)/.local/bin/flint
