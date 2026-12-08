BIN  := jolt
ARGS ?=

.PHONY: build web go dev demo test vet tidy clean

## build: frontend (bun) + Go binary ./jolt with the frontend embedded
build: web go

web:
	cd web && bun install --frozen-lockfile && bun run build

go:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BIN) ./cmd/jolt

## dev: Go backend on :8080 plus the Vite dev server on :5173 (proxies /api and /auth)
dev:
	@trap 'kill 0' INT TERM EXIT; \
	go run ./cmd/jolt $(ARGS) & \
	(cd web && bun run dev) & \
	wait

## demo: run against the in-memory demo Jira (no Atlassian app needed)
demo:
	go run ./cmd/jolt --demo $(ARGS)

test:
	go test -race ./...

vet:
	go vet ./...

tidy:
	go mod tidy

clean:
	rm -f $(BIN)
