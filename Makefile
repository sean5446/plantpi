PI_HOST ?= orangepi@zero.local
APP_DIR ?= /home/orangepi/plantpi
BINARY  ?= dist/plantpi
# Orange Pi Zero 2W (Allwinner H618) runs a 64-bit OS, as did the Pi Zero 2 W.
# For a 32-bit Pi Zero W use:
#   make deploy GOARCH=arm GOARM=6
GOARCH  ?= arm64
GOARM   ?= 6

.PHONY: build deploy run test clean

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=$(GOARCH) GOARM=$(GOARM) go build -trimpath -ldflags="-s -w" -o $(BINARY) .

# Keep the binary, database, logs and frames together under APP_DIR. Copy
# alongside the running binary, then rename over it: a direct scp fails with
# ETXTBSY while the old binary is executing, while rename swaps the directory
# entry without touching the running inode.
deploy: build
	ssh $(PI_HOST) 'mkdir -p $(APP_DIR)/bin $(APP_DIR)/data $(APP_DIR)/logs $(APP_DIR)/frames'
	scp $(BINARY) $(PI_HOST):$(APP_DIR)/bin/plantpi.new
	ssh $(PI_HOST) 'chmod +x $(APP_DIR)/bin/plantpi.new && mv $(APP_DIR)/bin/plantpi.new $(APP_DIR)/bin/plantpi && systemctl --user restart plantpi'

run:
	go run .

test:
	go test ./...
	bash deploy/setup-system_test.sh

clean:
	rm -rf dist
