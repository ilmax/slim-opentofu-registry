IMAGE ?= ghcr.io/ilmax/slim-opentofu-registry
CHART := charts/slim-opentofu-registry
PLATFORMS ?= linux/amd64,linux/arm64
DOCKER_BUILD_EXTRA_ARGS ?=

.PHONY: go-build
go-build:
	go test ./cmd/refresh/
	go build -o /tmp/refresh ./cmd/refresh

.PHONY: helm-lint
helm-lint:
	helm lint $(CHART)

.PHONY: helm-template
helm-template:
	helm template test $(CHART) --namespace registry

# Builds the image locally (no push). Set PLATFORMS=linux/arm64 for a single arch.
.PHONY: docker-build
docker-build:
	@set -e; \
	TAG=$$(git describe --tags --always --dirty 2>/dev/null || echo dev); \
	echo "Building $(PLATFORMS) as $(IMAGE):$$TAG"; \
	docker buildx build --provenance=false --platform $(PLATFORMS) $(DOCKER_BUILD_EXTRA_ARGS) \
	  --build-arg VERSION="$$TAG" \
	  --build-arg REVISION="$$(git rev-parse HEAD 2>/dev/null || echo unknown)" \
	  --build-arg CREATED="$$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
	  -t $(IMAGE):$$TAG -f Dockerfile .

.PHONY: ci
ci: go-build helm-lint helm-template docker-build
