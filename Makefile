WAILS   ?= $(shell go env GOPATH)/bin/wails3
export GOPROXY ?= https://proxy.golang.org,direct

PG_PORT ?= 55432
CH_HTTP_PORT ?= 58123
MYSQL_PORT ?= 53306
MARIADB_PORT ?= 53307

.PHONY: dev build server headless docs vuln test test-go test-headless test-web test-integration test-db-up test-db-down install lint vet-windows

dev: ## Run with live reload (Go rebuilds on change, the page reloads)
	$(WAILS) task dev

build: ## Build build/bin/flint.app
	$(WAILS) task package

server: ## Flint as an HTTP server for a browser, no window (http://localhost:8080)
	$(WAILS) task server -- "$(CURDIR)"

VERSION ?= dev

headless: ## build/bin/flint-headless: no window, no GTK or WebKit, static (Linux; see site/how-to/run-flint-headless.md)
	CGO_ENABLED=0 go build -tags server,headless -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o build/bin/flint-headless .

test: test-go test-web ## Unit tests (Go + frontend)

test-go:
	go test ./internal/... -race -cover

test-headless: ## The headless build's tests: the root package and the daemon's packages, no cgo, so no -race
	CGO_ENABLED=0 go test -tags server,headless . ./internal/console/ ./internal/daemon/ ./internal/cli/...

test-web:
	cd frontend && npm run typecheck && npm test

test-db-up: ## Throwaway Postgres, ClickHouse, MySQL and MariaDB for integration tests
	docker run -d --rm --name flint-test-pg -e POSTGRES_PASSWORD=flint-test -p $(PG_PORT):5432 postgres:16-alpine
	docker run -d --rm --name flint-test-ch -e CLICKHOUSE_USER=flint -e CLICKHOUSE_PASSWORD=flint-test \
		-p $(CH_HTTP_PORT):8123 clickhouse/clickhouse-server:24.8-alpine
	docker run -d --rm --name flint-test-mysql -e MYSQL_ROOT_PASSWORD=flint-test -p $(MYSQL_PORT):3306 mysql:8.4
	docker run -d --rm --name flint-test-mariadb -e MARIADB_ROOT_PASSWORD=flint-test -p $(MARIADB_PORT):3306 mariadb:11.4

test-db-down:
	docker rm -f flint-test-pg flint-test-ch flint-test-mysql flint-test-mariadb

test-integration: ## Requires `make test-db-up`
	FLINT_TEST_PG=localhost:$(PG_PORT) FLINT_TEST_CH_HTTP=localhost:$(CH_HTTP_PORT) \
	FLINT_TEST_MYSQL=localhost:$(MYSQL_PORT) FLINT_TEST_MARIADB=localhost:$(MARIADB_PORT) \
		go test -tags integration -count=1 ./internal/db/

lint:
	go vet ./...
	gofmt -l . | grep -v '^frontend/node_modules/' | (! grep .)

vet-windows: ## Check that Flint compiles for Windows (amd64 and arm64) and every package is classified; needs a built frontend (go run ../cmd/webbuild in frontend/)
	for arch in amd64 arm64; do \
		GOOS=windows GOARCH=$$arch go vet ./... && \
		GOOS=windows GOARCH=$$arch CGO_ENABLED=0 go build -tags production -o /dev/null . && \
		GOOS=windows GOARCH=$$arch CGO_ENABLED=0 go build -o /dev/null ./cmd/flint-console || exit 1; \
	done
	scripts/windows-packages.sh check

docs: ## Build the user docs into _site/ and preview them at http://localhost:8090
	go run ./cmd/docsite -serve :8090

vuln: ## Known vulnerabilities in Go and runtime npm dependencies
	go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
	cd frontend && npm audit --omit=dev

install: build ## Copy to /Applications and add a `flint` command to ~/.local/bin
	rm -rf /Applications/flint.app && cp -R build/bin/flint.app /Applications/
	mkdir -p $(HOME)/.local/bin
	install -m 755 scripts/flint $(HOME)/.local/bin/flint
