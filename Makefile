.PHONY: build test run echo

build:
	go build -o bin/flowproxy ./cmd/flowproxy
	go build -o bin/echoserver ./cmd/echoserver

test:
	go test -race ./...

run: build
	./bin/flowproxy -config configs/flowproxy.yaml

echo: build
	./bin/echoserver -port 8081
