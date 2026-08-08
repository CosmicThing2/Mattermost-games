GO ?= go
GOFMT ?= gofmt

PLUGIN_ID ?= com.cosmicthing2.games
PLUGIN_VERSION ?= 1.0.0
BUNDLE_NAME ?= $(PLUGIN_ID)-$(PLUGIN_VERSION).tar.gz

# The platforms Mattermost servers are commonly deployed on. plugin.json lists
# an executable for each of these, so the bundle has to contain them all.
PLATFORMS ?= linux-amd64 linux-arm64 darwin-amd64 darwin-arm64 windows-amd64

.PHONY: all
all: check-style test dist

## Install and tidy dependencies.
.PHONY: deps
deps:
	$(GO) mod tidy

## Report anything unformatted, then vet.
.PHONY: check-style
check-style:
	@echo "Checking formatting"
	@unformatted=$$($(GOFMT) -l server); \
	if [ -n "$$unformatted" ]; then \
		echo "The following files need gofmt:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	@echo "Vetting"
	$(GO) vet ./...

## Run the test suite.
.PHONY: test
test:
	$(GO) test ./... -race -count=1

## Run the test suite and write a coverage profile.
.PHONY: coverage
coverage:
	$(GO) test ./... -coverprofile=coverage.out -count=1
	$(GO) tool cover -func=coverage.out | tail -1

## Cross-compile the server binaries into server/dist.
.PHONY: server
server:
	@mkdir -p server/dist
	@for platform in $(PLATFORMS); do \
		os=$${platform%-*}; \
		arch=$${platform#*-}; \
		output=server/dist/plugin-$$platform; \
		if [ "$$os" = "windows" ]; then output=$$output.exe; fi; \
		echo "Building $$output"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 $(GO) build -trimpath -o $$output ./server || exit 1; \
	done

## Assemble the installable plugin bundle.
.PHONY: bundle
bundle:
	rm -rf dist/$(PLUGIN_ID)
	mkdir -p dist/$(PLUGIN_ID)
	cp plugin.json dist/$(PLUGIN_ID)/
	cp -r server/dist dist/$(PLUGIN_ID)/server
	cd dist && tar -cvzf $(BUNDLE_NAME) $(PLUGIN_ID)
	@echo "Bundle built at dist/$(BUNDLE_NAME)"

## Build everything an administrator needs to upload.
.PHONY: dist
dist: server bundle

## Remove build output.
.PHONY: clean
clean:
	rm -rf dist server/dist coverage.out

## Show the available targets.
.PHONY: help
help:
	@grep -B1 '^\.PHONY:' Makefile | grep '^##' | sed 's/^## //'
