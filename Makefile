PI_HOST ?= pi@zero.local
BINARY  ?= dist/plantpi

.PHONY: build deploy run test clean

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build -trimpath -ldflags="-s -w" -o $(BINARY) .

deploy: build
	scp $(BINARY) $(PI_HOST):~/plantpi

run:
	go run .

test:
	go test ./...

clean:
	rm -rf dist
