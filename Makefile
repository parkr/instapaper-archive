PKG=github.com/parkr/instapaper-archive/v2
REV ?=$(shell git rev-parse HEAD)
TAG=ghcr.io/parkr/instapaper-archive:$(REV)

all: fmt build test

fmt:
	go fmt $(PKG)/...

build:
	go build -o . $(PKG)/...

test:
	go test $(PKG)/...

docker-build:
	docker build -t $(TAG) .

docker-test: docker-build
	docker run --rm $(TAG) -h
	docker run --rm --entrypoint instapaper-archive-fetch $(TAG) -h
	docker run --rm --entrypoint instapaper-archive-render $(TAG) -h
	docker run --rm --entrypoint instapaper-archive-migrate-v1 $(TAG) -h

docker-release: docker-build
	docker push $(TAG)

dive: docker-build
	dive $(TAG)

env:
	@echo $(TAG)
