.PHONY: build test dev deploy

build:
	bash scripts/build-wasm.sh

test:
	go test ./...

dev:
	wrangler dev

deploy:
	wrangler deploy
