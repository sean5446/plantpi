PI_HOST ?= queso@zero.local
BINARY  ?= dist/plantpi
# Pi Zero 2 W here runs a 64-bit OS. For a 32-bit Pi Zero W use:
#   make deploy GOARCH=arm GOARM=6
GOARCH  ?= arm64
GOARM   ?= 6

.PHONY: build deploy run test clean

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) GOARM=$(GOARM) go build -trimpath -ldflags="-s -w" -o $(BINARY) .

# Copy alongside the running binary, then rename over it. A direct scp fails
# with ETXTBSY while the old binary is executing; rename swaps the directory
# entry without touching the running inode.
deploy: build
	scp $(BINARY) $(PI_HOST):~/plantpi.new
	ssh $(PI_HOST) 'chmod +x ~/plantpi.new && mv ~/plantpi.new ~/plantpi && systemctl --user restart plantpi'

run:
	go run .

test:
	go test ./...

clean:
	rm -rf dist
