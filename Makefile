.PHONY: build test run

build:
	go build -o bin/goproxy ./cmd/goproxy

test:
	go test ./...

run: build
	./bin/goproxy -config config.yaml
