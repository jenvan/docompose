.PHONY: build test race vet frontend build-embed run

build:
	go build ./cmd/docompose

frontend:
	pnpm --dir web build

build-embed: frontend
	go build ./cmd/docompose

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

run:
	go run ./cmd/docompose --web-dev
